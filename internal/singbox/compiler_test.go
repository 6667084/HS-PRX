package singbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/6667084/HS-PRX/internal/config"
)

func TestCompileModesAndUnmatchedDefaultProxy(t *testing.T) {
	rulesDir := t.TempDir()
	for _, f := range []string{"geosite-cn.srs", "geoip-cn.srs", "geosite-private.srs"} {
		if err := os.WriteFile(filepath.Join(rulesDir, f), []byte("SRS-dummy-binary-payload"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	baseCfg := config.DefaultConfig()
	baseCfg.Nodes = []config.Node{
		{ID: "n1", Name: "N1", Server: "127.0.0.1", Port: 10001, Password: "p1", SNI: "127.0.0.1", Insecure: true, Enabled: true},
		{ID: "n2", Name: "N2", Server: "n2.example.com", Port: 443, Password: "p2", SNI: "n2.example.com", Enabled: true},
	}
	baseCfg.Endpoints = []config.Endpoint{
		{
			ID: "ep-default", Name: "Mixed", Protocol: config.ProtocolMixed, Listen: "127.0.0.1", Port: 23333,
			Auth: config.AuthConfig{Enabled: true, Username: "u", Password: "p"}, NodeIDs: []string{"n1", "n2"}, Enabled: true,
		},
		{
			ID: "ep-socks", Name: "Socks", Protocol: config.ProtocolSOCKS5, Listen: "0.0.0.0", Port: 23335,
			NodeIDs: []string{"n2"}, Enabled: true,
		},
	}
	baseCfg.Routing.Whitelist = []string{"direct.local"}
	baseCfg.Routing.Blacklist = []string{"force.proxy.test"}
	baseCfg.Routing.Block = []string{"ads.bad"}

	for _, mode := range []string{config.RouteBypassCN, config.RouteWhitelist, config.RouteBlacklist} {
		cfg := baseCfg.Clone()
		cfg.Routing.Mode = mode
		raw, meta, err := Compile(CompileOptions{
			Config:        cfg,
			RulesDir:      rulesDir,
			ClashAddr:     "127.0.0.1:19090",
			ClashSecret:   "sec",
			ProbeAddr:     "127.0.0.1:19091",
			ProbeSecret:   "psec",
			InitialActive: map[string]string{"ep-default": "n2"},
		})
		if err != nil {
			t.Fatalf("Compile(%s) failed: %v", mode, err)
		}
		if strings.Contains(string(raw), "tcp_fast_open") {
			t.Fatalf("Compile(%s) must never emit tcp_fast_open on anytls", mode)
		}
		wantRuleCount := 1 // geosite-private only when bypass_private=true outside bypass_cn
		if mode == config.RouteBypassCN {
			wantRuleCount = 3
		}
		if len(meta.LoadedRuleSets) != wantRuleCount {
			t.Fatalf("Compile(%s): expected %d rule-sets loaded, got %v", mode, wantRuleCount, meta.LoadedRuleSets)
		}

		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("invalid JSON: %v", err)
		}

		// Verify selector preserves InitialActive n2.
		outbounds := doc["outbounds"].([]any)
		foundPool := false
		for _, item := range outbounds {
			ob := item.(map[string]any)
			if ob["tag"] == "pool-ep-default" {
				foundPool = true
				if ob["default"] != "node-n2" {
					t.Fatalf("expected selector default node-n2, got %v", ob["default"])
				}
			}
			if ob["tag"] == "node-n1" {
				tlsObj := ob["tls"].(map[string]any)
				if _, hasSNI := tlsObj["server_name"]; hasSNI {
					t.Fatalf("expected IP server_name to be omitted, got %v", tlsObj["server_name"])
				}
			}
		}
		if !foundPool {
			t.Fatalf("pool-ep-default not found in outbounds")
		}

		// Verify socks5 mapped to sing-box type "socks".
		inbounds := doc["inbounds"].([]any)
		foundSocks := false
		for _, item := range inbounds {
			inb := item.(map[string]any)
			if inb["tag"] == "ep-ep-socks" && inb["type"] == "socks" {
				foundSocks = true
			}
		}
		if !foundSocks {
			t.Fatalf("expected ep-socks inbound with type=socks")
		}

		// Verify split leak-free DNS is configured with remote DoH detoured through proxy pool.
		if !meta.RemoteDNSEnabled {
			t.Fatalf("mode %s expected RemoteDNSEnabled=true", mode)
		}
		dnsObj := doc["dns"].(map[string]any)
		if dnsObj["final"] != TagDNSRemote {
			t.Fatalf("mode %s expected dns.final=%s, got %v", mode, TagDNSRemote, dnsObj["final"])
		}
		if dnsObj["cache_capacity"] != float64(8192) {
			t.Fatalf("mode %s expected dns.cache_capacity=8192, got %v", mode, dnsObj["cache_capacity"])
		}
		if dnsObj["optimistic"] != true {
			t.Fatalf("mode %s expected dns.optimistic=true, got %v", mode, dnsObj["optimistic"])
		}
		dnsServers := dnsObj["servers"].([]any)
		foundRemoteDetour := false
		for _, item := range dnsServers {
			s := item.(map[string]any)
			if s["tag"] == TagDNSRemote && s["type"] == "udp" && s["detour"] == "pool-ep-default" {
				foundRemoteDetour = true
			}
		}
		if !foundRemoteDetour {
			t.Fatalf("mode %s missing fast remote UDP server detoured via pool-ep-default", mode)
		}

		// Verify unmatched catch-all for ep-default routes to pool-ep-default in ALL 3 modes,
		// DNS hijacking is enabled, and final global route is fail-closed reject.
		route := doc["route"].(map[string]any)
		rules := route["rules"].([]any)
		foundCatchAll := false
		foundHijackDNS := false
		for _, r := range rules {
			rm := r.(map[string]any)
			inbs, _ := rm["inbound"].([]any)
			if len(inbs) == 1 && inbs[0] == "ep-ep-default" && rm["outbound"] == "pool-ep-default" && rm["domain_suffix"] == nil && rm["ip_cidr"] == nil {
				foundCatchAll = true
			}
			if rm["action"] == "hijack-dns" {
				foundHijackDNS = true
			}
		}
		if !foundCatchAll {
			t.Fatalf("mode %s missing unmatched default proxy catch-all for ep-default", mode)
		}
		if !foundHijackDNS {
			t.Fatalf("mode %s missing hijack-dns rule", mode)
		}
		lastRule := rules[len(rules)-1].(map[string]any)
		if lastRule["action"] != "reject" {
			t.Fatalf("mode %s expected fail-closed final reject rule, got %v", mode, lastRule)
		}
	}
}

func TestCompileRemoteDNSDoH3AndCustomCache(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Nodes = []config.Node{
		{ID: "n1", Name: "N1", Server: "n1.example.com", Port: 443, Password: "p1", SNI: "n1.example.com", Enabled: true},
	}
	cfg.Endpoints = []config.Endpoint{
		{ID: "ep-default", Name: "默认端口", Protocol: config.ProtocolMixed, Listen: "127.0.0.1", Port: 23333, NodeIDs: []string{"n1"}, Enabled: true},
	}
	cfg.DNS.RemoteDNS = "h3://1.1.1.1/dns-query"
	cfg.DNS.CacheCapacity = 4096
	cfg.DNS.OptimisticCache = false

	raw, meta, err := Compile(CompileOptions{
		Config:      cfg,
		RulesDir:    t.TempDir(),
		ClashAddr:   "127.0.0.1:19090",
		ClashSecret: "sec",
		ProbeAddr:   "127.0.0.1:19091",
		ProbeSecret: "psec",
	})
	if err != nil {
		t.Fatalf("Compile DoH3 failed: %v", err)
	}
	if !meta.RemoteDNSEnabled {
		t.Fatalf("expected RemoteDNSEnabled=true")
	}

	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	dnsObj := doc["dns"].(map[string]any)
	if dnsObj["cache_capacity"] != float64(4096) {
		t.Fatalf("expected cache_capacity=4096, got %v", dnsObj["cache_capacity"])
	}
	if _, hasOpt := dnsObj["optimistic"]; hasOpt {
		t.Fatalf("expected optimistic omitted when false, got %v", dnsObj["optimistic"])
	}

	foundH3 := false
	for _, item := range dnsObj["servers"].([]any) {
		s := item.(map[string]any)
		if s["tag"] == TagDNSRemote {
			if s["type"] == "h3" && s["server"] == "1.1.1.1" && s["path"] == "/dns-query" && s["detour"] == "pool-ep-default" {
				foundH3 = true
			}
		}
	}
	if !foundH3 {
		t.Fatalf("expected h3 remote DNS server detoured via pool-ep-default, got %v", dnsObj["servers"])
	}
}

func TestCompileEndpointBoundToNodeGroupFollowsGroupOrder(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Groups = []config.NodeGroup{
		{ID: "grp-us", Name: "US"},
		{ID: "grp-jp", Name: "JP"},
	}
	cfg.Nodes = []config.Node{
		{ID: "us-2", Name: "US-2", GroupID: "grp-us", Server: "us2.example.com", Port: 443, Password: "p", Enabled: true},
		{ID: "jp-1", Name: "JP-1", GroupID: "grp-jp", Server: "jp1.example.com", Port: 443, Password: "p", Enabled: true},
		{ID: "us-1", Name: "US-1", GroupID: "grp-us", Server: "us1.example.com", Port: 443, Password: "p", Enabled: true},
		{ID: "us-off", Name: "US-Off", GroupID: "grp-us", Server: "usoff.example.com", Port: 443, Password: "p", Enabled: false},
	}
	cfg.Endpoints = []config.Endpoint{
		{
			ID: "ep-us", Name: "美国专用口", Protocol: config.ProtocolMixed,
			Listen: "127.0.0.1", Port: 23333, GroupID: "grp-us", Enabled: true,
		},
	}

	raw, meta, err := Compile(CompileOptions{
		Config:      cfg,
		RulesDir:    t.TempDir(),
		ClashAddr:   "127.0.0.1:19090",
		ClashSecret: "sec",
		ProbeAddr:   "127.0.0.1:19091",
		ProbeSecret: "psec",
	})
	if err != nil {
		t.Fatalf("Compile group-bound endpoint failed: %v", err)
	}
	gotNodes := meta.EndpointNodes["ep-us"]
	if len(gotNodes) != 2 || gotNodes[0] != "us-2" || gotNodes[1] != "us-1" {
		t.Fatalf("expected group order [us-2 us-1], got %v", gotNodes)
	}

	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	foundPool := false
	for _, item := range doc["outbounds"].([]any) {
		ob := item.(map[string]any)
		if ob["tag"] == "pool-ep-us" {
			foundPool = true
			outs := ob["outbounds"].([]any)
			if len(outs) != 2 || outs[0] != "node-us-2" || outs[1] != "node-us-1" || ob["default"] != "node-us-2" {
				t.Fatalf("unexpected group selector outbounds=%v default=%v", outs, ob["default"])
			}
		}
	}
	if !foundPool {
		t.Fatalf("pool-ep-us not found")
	}
}

func TestCompileIPv6RejectAndEnhancedRuleSets(t *testing.T) {
	rulesDir := t.TempDir()
	for _, f := range BundledRuleFilenames {
		if err := os.WriteFile(filepath.Join(rulesDir, f), []byte("SRS-dummy-binary-payload"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cfg := config.DefaultConfig()
	cfg.Nodes = []config.Node{
		{ID: "n1", Name: "N1", Server: "n1.example.com", Port: 443, Password: "p1", Enabled: true},
	}
	cfg.Endpoints = []config.Endpoint{
		{ID: "ep-default", Name: "Mixed", Protocol: config.ProtocolMixed, Listen: "127.0.0.1", Port: 23333, NodeIDs: []string{"n1"}, Enabled: true},
	}
	cfg.Routing.Mode = config.RouteBypassCN
	cfg.Routing.IPv6Mode = config.IPv6ModeReject
	cfg.Routing.BypassPrivate = true
	cfg.Routing.BlockAds = true
	cfg.Routing.BlockUDP443 = true
	cfg.Routing.Whitelist = []string{"allow.ads.example"}
	cfg.DNS.ResolveForIPRules = true

	raw, meta, err := Compile(CompileOptions{
		Config:      cfg,
		RulesDir:    rulesDir,
		ClashAddr:   "127.0.0.1:19090",
		ClashSecret: "sec",
		ProbeAddr:   "127.0.0.1:19091",
		ProbeSecret: "psec",
	})
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	if len(meta.LoadedRuleSets) != len(BundledRuleFilenames) {
		t.Fatalf("expected %d rule-sets loaded, got %v", len(BundledRuleFilenames), meta.LoadedRuleSets)
	}

	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}

	// Direct outbound should use ipv4_only domain_resolver when ipv6_mode=reject.
	foundDirectV4 := false
	for _, item := range doc["outbounds"].([]any) {
		ob := item.(map[string]any)
		if ob["tag"] == TagDirect {
			dr, _ := ob["domain_resolver"].(map[string]any)
			if dr != nil && dr["server"] == TagDNSDirect && dr["strategy"] == "ipv4_only" {
				foundDirectV4 = true
			}
		}
	}
	if !foundDirectV4 {
		t.Fatalf("expected direct outbound to have ipv4_only domain_resolver in ipv6 reject mode")
	}

	// DNS rules must answer AAAA with empty NOERROR for proxy inbound and route Google before CN.
	dnsRules := doc["dns"].(map[string]any)["rules"].([]any)
	firstDNS := dnsRules[0].(map[string]any)
	if firstDNS["action"] != "predefined" || firstDNS["rcode"] != "NOERROR" {
		t.Fatalf("expected first DNS rule to be AAAA predefined NOERROR, got %v", firstDNS)
	}
	idxDNSGoogle, idxDNSCN, idxDNSAds, idxDNSWL := -1, -1, -1, -1
	for i, item := range dnsRules {
		r := item.(map[string]any)
		if ds, ok := r["domain_suffix"].([]any); ok && len(ds) == 1 && ds[0] == "allow.ads.example" {
			idxDNSWL = i
		}
		if rs, ok := r["rule_set"].([]any); ok {
			for _, s := range rs {
				switch s {
				case RuleGeositeAds:
					idxDNSAds = i
				case RuleGeositeGgl:
					idxDNSGoogle = i
				case RuleGeositeCN:
					idxDNSCN = i
				}
			}
		}
	}
	if idxDNSWL < 0 || idxDNSAds < 0 || idxDNSWL >= idxDNSAds {
		t.Fatalf("expected user whitelist before ad-block in DNS rules: wl=%d ads=%d", idxDNSWL, idxDNSAds)
	}
	if idxDNSGoogle < 0 || idxDNSCN < 0 || idxDNSGoogle >= idxDNSCN {
		t.Fatalf("expected geosite-google before geosite-cn in DNS rules: google=%d cn=%d", idxDNSGoogle, idxDNSCN)
	}

	// Route rules: logical IPv6 reject BEFORE sniff, UDP/443 reject, whitelist before ads, google before cn before !cn before resolve(ipv4_only).
	routeRules := doc["route"].(map[string]any)["rules"].([]any)
	idxIPv6, idxSniff, idxUDP443, idxWL, idxAds, idxGoogle, idxCN, idxNotCN, idxResolve := -1, -1, -1, -1, -1, -1, -1, -1, -1
	for i, item := range routeRules {
		r := item.(map[string]any)
		if r["type"] == "logical" && r["action"] == "reject" && r["no_drop"] == true {
			idxIPv6 = i
		}
		if r["action"] == "sniff" {
			idxSniff = i
		}
		if r["action"] == "reject" && r["port"] != nil {
			idxUDP443 = i
		}
		if ds, ok := r["domain_suffix"].([]any); ok && len(ds) == 1 && ds[0] == "allow.ads.example" {
			idxWL = i
		}
		if rs, ok := r["rule_set"].([]any); ok {
			for _, s := range rs {
				switch s {
				case RuleGeositeAds:
					idxAds = i
				case RuleGeositeGgl:
					idxGoogle = i
				case RuleGeositeCN:
					idxCN = i
				case RuleGeositeNotCN:
					idxNotCN = i
				}
			}
		}
		if r["action"] == "resolve" {
			idxResolve = i
			if r["strategy"] != "ipv4_only" {
				t.Fatalf("expected resolve strategy=ipv4_only in ipv6 reject mode, got %v", r["strategy"])
			}
		}
	}
	if idxIPv6 < 0 || idxSniff < 0 || idxIPv6 >= idxSniff {
		t.Fatalf("expected IPv6 reject rule before sniff: ipv6=%d sniff=%d", idxIPv6, idxSniff)
	}
	if idxUDP443 < 0 || idxWL < 0 || idxAds < 0 || idxWL >= idxAds {
		t.Fatalf("expected udp/443 and whitelist before ads: udp=%d wl=%d ads=%d", idxUDP443, idxWL, idxAds)
	}
	if idxGoogle < 0 || idxCN < 0 || idxNotCN < 0 || idxResolve < 0 {
		t.Fatalf("missing enhanced route rules: google=%d cn=%d !cn=%d resolve=%d", idxGoogle, idxCN, idxNotCN, idxResolve)
	}
	if !(idxGoogle < idxCN && idxCN < idxNotCN && idxNotCN < idxResolve) {
		t.Fatalf("unexpected rule order: google=%d cn=%d !cn=%d resolve=%d", idxGoogle, idxCN, idxNotCN, idxResolve)
	}

	// Negative case: ipv6_mode=allow must omit AAAA block, direct ipv4_only resolver, and IPv6 reject rule.
	cfgAllow := cfg.Clone()
	cfgAllow.Routing.IPv6Mode = config.IPv6ModeAllow
	cfgAllow.Routing.BlockAds = false
	cfgAllow.Routing.BlockUDP443 = false
	rawAllow, _, err := Compile(CompileOptions{
		Config:      cfgAllow,
		RulesDir:    rulesDir,
		ClashAddr:   "127.0.0.1:19090",
		ClashSecret: "sec",
	})
	if err != nil {
		t.Fatalf("Compile(allow) failed: %v", err)
	}
	if strings.Contains(string(rawAllow), `"query_type"`) {
		t.Fatalf("ipv6_mode=allow must not emit AAAA block rule: %s", string(rawAllow))
	}
	var allowDoc map[string]any
	if err := json.Unmarshal(rawAllow, &allowDoc); err != nil {
		t.Fatal(err)
	}
	for _, item := range allowDoc["route"].(map[string]any)["rules"].([]any) {
		r := item.(map[string]any)
		if r["action"] == "reject" && (r["ip_version"] == float64(6) || r["type"] == "logical") {
			t.Fatalf("ipv6_mode=allow must not emit IPv6 reject rule: %v", r)
		}
	}
}

func TestCompileDefaultSkipsResolveAndSplitsDNSAndHosts(t *testing.T) {
	rulesDir := t.TempDir()
	for _, f := range BundledRuleFilenames {
		if err := os.WriteFile(filepath.Join(rulesDir, f), []byte("SRS-dummy-binary-payload"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Default config: resolve_for_ip_rules=false -> NO action:resolve, scoped sniff, AnyTLS warm pool, interrupt_exist_connections=false.
	cfg := config.DefaultConfig()
	cfg.Nodes = []config.Node{
		{ID: "n1", Name: "N1", Server: "n1.example.com", Port: 443, Password: "p1", Enabled: true},
		{ID: "n2", Name: "N2", Server: "n2.example.com", Port: 443, Password: "p2", Enabled: true},
	}
	cfg.Endpoints = []config.Endpoint{
		{ID: "ep-default", Name: "Mixed", Protocol: config.ProtocolMixed, Listen: "127.0.0.1", Port: 23333, NodeIDs: []string{"n1", "n2"}, Enabled: true},
	}
	cfg.DNS.Hosts = []config.HostEntry{
		{Domain: "custom.example.test", Addresses: []string{"192.0.2.10", "2001:db8::1"}, Enabled: true},
		{Domain: "disabled.example.test", Addresses: []string{"192.0.2.20"}, Enabled: false},
	}

	raw, _, err := Compile(CompileOptions{
		Config:      cfg,
		RulesDir:    rulesDir,
		ClashAddr:   "127.0.0.1:19090",
		ClashSecret: "sec",
	})
	if err != nil {
		t.Fatalf("Compile default failed: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}

	// Verify AnyTLS warm defaults + selector interrupt_exist_connections=false.
	for _, item := range doc["outbounds"].([]any) {
		ob := item.(map[string]any)
		switch ob["tag"] {
		case "node-n1":
			if ob["idle_session_check_interval"] != "30s" || ob["idle_session_timeout"] != "90s" || ob["min_idle_session"] != float64(1) {
				t.Fatalf("unexpected AnyTLS pool defaults on node-n1: %v", ob)
			}
		case "pool-ep-default":
			if ob["interrupt_exist_connections"] != false {
				t.Fatalf("expected selector interrupt_exist_connections=false, got %v", ob["interrupt_exist_connections"])
			}
		}
	}

	// Verify no action:resolve, no unconditional sniff, and custom host route-options BEFORE sniff.
	routeRules := doc["route"].(map[string]any)["rules"].([]any)
	idxHostOpt, idxFirstSniff := -1, -1
	for i, item := range routeRules {
		r := item.(map[string]any)
		if r["action"] == "resolve" {
			t.Fatalf("default config with resolve_for_ip_rules=false must not emit action:resolve")
		}
		if r["action"] == "route-options" && r["override_address"] == "192.0.2.10" {
			idxHostOpt = i
		}
		if r["action"] == "sniff" {
			if idxFirstSniff < 0 {
				idxFirstSniff = i
			}
			if r["port"] == nil && r["ip_version"] == nil {
				t.Fatalf("unconditional sniff must not be emitted: %v", r)
			}
		}
	}
	if idxHostOpt < 0 || idxFirstSniff < 0 || idxHostOpt >= idxFirstSniff {
		t.Fatalf("expected custom host route-options before sniff: host=%d sniff=%d", idxHostOpt, idxFirstSniff)
	}

	// Verify dns-hosts server filters out public IPv6 when ipv6_mode=reject and sets empty path.
	dnsServers := doc["dns"].(map[string]any)["servers"].([]any)
	foundHostsSrv := false
	for _, item := range dnsServers {
		s := item.(map[string]any)
		if s["tag"] == TagDNSHosts {
			foundHostsSrv = true
			predef := s["predefined"].(map[string]any)
			ips := predef["custom.example.test"].([]any)
			if len(ips) != 1 || ips[0] != "192.0.2.10" {
				t.Fatalf("expected ipv6_mode=reject to keep only IPv4 in dns-hosts, got %v", ips)
			}
			if _, exists := predef["disabled.example.test"]; exists {
				t.Fatalf("disabled custom host must not be compiled")
			}
		}
	}
	if !foundHostsSrv {
		t.Fatalf("missing dns-hosts server")
	}

	// 2. cn_whitelist split mode emits evaluate + match_response + geoip-cn + speculative + action:resolve.
	cfgCN := cfg.Clone()
	cfgCN.DNS.SplitMode = config.DNSSplitCNWhitelist
	rawCN, metaCN, err := Compile(CompileOptions{
		Config:      cfgCN,
		RulesDir:    rulesDir,
		ClashAddr:   "127.0.0.1:19090",
		ClashSecret: "sec",
	})
	if err != nil {
		t.Fatalf("Compile cn_whitelist failed: %v", err)
	}
	if !metaCN.RemoteDNSActive {
		t.Fatalf("expected RemoteDNSActive=true in cn_whitelist mode")
	}
	if !strings.Contains(string(rawCN), `"match_response"`) || !strings.Contains(string(rawCN), `"speculative"`) || !strings.Contains(string(rawCN), `"resolve"`) {
		t.Fatalf("cn_whitelist missing expected evaluate/match_response/speculative/resolve rules")
	}

	// 3. whitelist mode must ignore stale blacklist CIDRs when deciding needsIPRules.
	cfgWL := cfg.Clone()
	cfgWL.Routing.Mode = config.RouteWhitelist
	cfgWL.Routing.BypassPrivate = false
	cfgWL.Routing.Blacklist = []string{"1.2.3.4/32"}
	cfgWL.DNS.ResolveForIPRules = true
	rawWL, _, err := Compile(CompileOptions{
		Config:      cfgWL,
		RulesDir:    rulesDir,
		ClashAddr:   "127.0.0.1:19090",
		ClashSecret: "sec",
	})
	if err != nil {
		t.Fatalf("Compile whitelist failed: %v", err)
	}
	if strings.Contains(string(rawWL), `"action": "resolve"`) {
		t.Fatalf("whitelist mode must not emit resolve solely for unused blacklist CIDRs")
	}

	// 4. CompileFingerprint ignores display-only changes and DNS candidate pool edits when active DNS unchanged.
	fp1, err := CompileFingerprint(cfg, rulesDir)
	if err != nil {
		t.Fatal(err)
	}
	cfgDisplayOnly := cfg.Clone()
	cfgDisplayOnly.Nodes[0].Name = "Renamed Node"
	cfgDisplayOnly.Endpoints[0].Name = "Renamed Port"
	cfgDisplayOnly.DNS.AutoFailover = !cfgDisplayOnly.DNS.AutoFailover
	cfgDisplayOnly.DNS.RemoteDNSList = append(cfgDisplayOnly.DNS.RemoteDNSList, "https://146.112.41.2/dns-query")
	fp2, err := CompileFingerprint(cfgDisplayOnly, rulesDir)
	if err != nil {
		t.Fatal(err)
	}
	if fp1 != fp2 {
		t.Fatalf("CompileFingerprint changed on non-data-plane edits: %s != %s", fp1, fp2)
	}
	cfgDataChange := cfg.Clone()
	cfgDataChange.DNS.RemoteDNS = "8.8.8.8"
	fp3, err := CompileFingerprint(cfgDataChange, rulesDir)
	if err != nil {
		t.Fatal(err)
	}
	if fp1 == fp3 {
		t.Fatalf("CompileFingerprint did not change when RemoteDNS changed")
	}
}

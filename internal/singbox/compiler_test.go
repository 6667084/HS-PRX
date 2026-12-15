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

	// Verify no catch-all action:resolve (only scoped direct-rule resolve for direct DNS backup),
	// no unconditional sniff, and custom host route-options BEFORE sniff.
	routeRules := doc["route"].(map[string]any)["rules"].([]any)
	idxHostOpt, idxFirstSniff := -1, -1
	for i, item := range routeRules {
		r := item.(map[string]any)
		if r["action"] == "resolve" && r["rule_set"] == nil && r["domain"] == nil && r["domain_suffix"] == nil && r["domain_keyword"] == nil && r["domain_regex"] == nil {
			t.Fatalf("default config with resolve_for_ip_rules=false must not emit unconditional catch-all action:resolve: %v", r)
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

	// 4. CompileFingerprint ignores display-only changes and remote candidate pool edits when active DNS unchanged,
	//    while toggling AutoFailover with multiple direct DNS candidates MUST change fingerprint (controls dns-direct-backup).
	fp1, err := CompileFingerprint(cfg, rulesDir)
	if err != nil {
		t.Fatal(err)
	}
	cfgDisplayOnly := cfg.Clone()
	cfgDisplayOnly.Nodes[0].Name = "Renamed Node"
	cfgDisplayOnly.Endpoints[0].Name = "Renamed Port"
	cfgDisplayOnly.DNS.RemoteDNSList = append(cfgDisplayOnly.DNS.RemoteDNSList, "https://146.112.41.2/dns-query")
	fp2, err := CompileFingerprint(cfgDisplayOnly, rulesDir)
	if err != nil {
		t.Fatal(err)
	}
	if fp1 != fp2 {
		t.Fatalf("CompileFingerprint changed on non-data-plane edits: %s != %s", fp1, fp2)
	}
	cfgToggleAutoFailover := cfg.Clone()
	cfgToggleAutoFailover.DNS.AutoFailover = !cfgToggleAutoFailover.DNS.AutoFailover
	fpAutoFailover, err := CompileFingerprint(cfgToggleAutoFailover, rulesDir)
	if err != nil {
		t.Fatal(err)
	}
	if fp1 == fpAutoFailover {
		t.Fatalf("CompileFingerprint must change when AutoFailover toggles in-core direct DNS backup")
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

func TestCompileDirectDNSBackupAndFinalActionDirect(t *testing.T) {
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
		{ID: "ep-default", Name: "Bound", Protocol: config.ProtocolMixed, Listen: "127.0.0.1", Port: 23333, NodeIDs: []string{"n1"}, Enabled: true},
		{ID: "ep-unbound", Name: "Unbound", Protocol: config.ProtocolMixed, Listen: "127.0.0.1", Port: 23334, NodeIDs: nil, Enabled: true},
	}
	cfg.DNS.DirectDNS = "223.5.5.5"
	cfg.DNS.DirectDNSList = []string{"223.5.5.5", "local", "119.29.29.29"}
	cfg.Routing.Mode = config.RouteBypassCN
	cfg.Routing.FinalAction = config.FinalActionDirect
	cfg.Routing.Blacklist = []string{"domain:proxy-me.example"}
	cfg.Routing.BlacklistAction = config.BlacklistActionProxy
	cfg.Normalize()

	raw, _, err := Compile(CompileOptions{
		Config:      cfg,
		RulesDir:    rulesDir,
		ClashAddr:   "127.0.0.1:19090",
		ClashSecret: "sec",
	})
	if err != nil {
		t.Fatalf("Compile direct-backup + final=direct failed: %v", err)
	}

	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}

	// 1. Verify dns-direct-backup server is compiled and dns.final is dns-direct (or evaluates to backup).
	dnsObj := doc["dns"].(map[string]any)
	foundBackup := false
	for _, item := range dnsObj["servers"].([]any) {
		s := item.(map[string]any)
		if s["tag"] == TagDNSDirectBackup && s["type"] == "local" {
			foundBackup = true
		}
	}
	if !foundBackup {
		t.Fatalf("expected %s server of type local, got %v", TagDNSDirectBackup, dnsObj["servers"])
	}
	if dnsObj["final"] != TagDNSDirectBackup {
		t.Fatalf("expected dns.final=%s (with catch-all evaluate on %s) under final_action=direct + backup, got %v", TagDNSDirectBackup, TagDNSDirect, dnsObj["final"])
	}
	// Verify single-direct-DNS (no backup) falls back to dns.final=dns-direct.
	cfgNoBackup := cfg.Clone()
	cfgNoBackup.DNS.DirectDNSList = []string{"223.5.5.5"}
	rawNoBackup, _, err := Compile(CompileOptions{
		Config:      cfgNoBackup,
		RulesDir:    rulesDir,
		ClashAddr:   "127.0.0.1:19090",
		ClashSecret: "sec",
	})
	if err != nil {
		t.Fatalf("Compile single-direct + final=direct failed: %v", err)
	}
	var docNoBackup map[string]any
	if err := json.Unmarshal(rawNoBackup, &docNoBackup); err != nil {
		t.Fatal(err)
	}
	if docNoBackup["dns"].(map[string]any)["final"] != TagDNSDirect {
		t.Fatalf("expected dns.final=%s without backup, got %v", TagDNSDirect, docNoBackup["dns"].(map[string]any)["final"])
	}

	// 2. Verify geosite-private omits NXDOMAIN from match_response when backup=local, while geosite-cn includes NXDOMAIN.
	dnsRules := dnsObj["rules"].([]any)
	foundPvtEvalNoNX, foundCNEvalWithNX, foundOverseasRemote := false, false, false
	for i, item := range dnsRules {
		r := item.(map[string]any)
		rs, _ := r["rule_set"].([]any)
		if r["action"] == "evaluate" && r["server"] == TagDNSDirect && len(rs) >= 1 && i+2 < len(dnsRules) {
			next1 := dnsRules[i+1].(map[string]any)
			next2 := dnsRules[i+2].(map[string]any)
			hasPvt, hasCN := false, false
			for _, s := range rs {
				if s == RuleGeositePvt {
					hasPvt = true
				}
				if s == RuleGeositeCN {
					hasCN = true
				}
			}
			if hasPvt && next1["response_rcode"] == "NOERROR" && next2["action"] == "route" && next2["server"] == TagDNSDirectBackup {
				foundPvtEvalNoNX = true
			}
			if hasCN && i+3 < len(dnsRules) {
				next3 := dnsRules[i+3].(map[string]any)
				if next1["response_rcode"] == "NOERROR" && next2["response_rcode"] == "NXDOMAIN" && next3["action"] == "route" && next3["server"] == TagDNSDirectBackup {
					foundCNEvalWithNX = true
				}
			}
		}
		if r["server"] == TagDNSRemote && len(rs) > 0 {
			for _, s := range rs {
				if s == RuleGeositeNotCN || s == RuleGeositeGgl {
					foundOverseasRemote = true
				}
			}
		}
	}
	if !foundPvtEvalNoNX {
		t.Fatalf("expected geosite-private evaluate rule to omit NXDOMAIN when primary!=local and backup==local")
	}
	if !foundCNEvalWithNX {
		t.Fatalf("expected geosite-cn evaluate rule to accept NOERROR+NXDOMAIN before falling back to backup")
	}
	if !foundOverseasRemote {
		t.Fatalf("expected known overseas rule-sets to keep using %s under final_action=direct", TagDNSRemote)
	}

	// 3. Security invariant: bound endpoint catch-all -> direct, unbound endpoint STILL -> reject, global final STILL -> reject!
	routeObj := doc["route"].(map[string]any)
	routeRules := routeObj["rules"].([]any)
	foundUnboundReject, foundBoundDirect, foundGlobalReject := false, false, false
	idxUnbound, idxBoundCatchAll := -1, -1
	for i, item := range routeRules {
		r := item.(map[string]any)
		inbs, _ := r["inbound"].([]any)
		if r["action"] == "reject" && len(inbs) == 1 && inbs[0] == EndpointInboundTag("ep-unbound") {
			foundUnboundReject = true
			idxUnbound = i
		}
		if r["outbound"] == TagDirect && len(inbs) == 1 && inbs[0] == EndpointInboundTag("ep-default") && r["rule_set"] == nil && r["domain_suffix"] == nil && r["ip_is_private"] == nil {
			foundBoundDirect = true
			idxBoundCatchAll = i
		}
		if i == len(routeRules)-1 && r["action"] == "reject" && r["inbound"] == nil {
			foundGlobalReject = true
		}
	}
	if !foundUnboundReject || !foundBoundDirect || !foundGlobalReject {
		t.Fatalf("fail-closed invariant mismatch: unboundReject=%v boundDirect=%v globalReject=%v", foundUnboundReject, foundBoundDirect, foundGlobalReject)
	}
	if idxUnbound >= idxBoundCatchAll {
		t.Fatalf("unbound reject (%d) must precede bound direct catch-all (%d)", idxUnbound, idxBoundCatchAll)
	}

	// 4. Blacklist(proxy) + final_action=direct: blacklist domains go to pool-ep-default & dns-remote, catch-all goes to direct.
	cfgBL := cfg.Clone()
	cfgBL.Routing.Mode = config.RouteBlacklist
	rawBL, _, err := Compile(CompileOptions{
		Config:      cfgBL,
		RulesDir:    rulesDir,
		ClashAddr:   "127.0.0.1:19090",
		ClashSecret: "sec",
	})
	if err != nil {
		t.Fatalf("Compile blacklist+direct failed: %v", err)
	}
	if !strings.Contains(string(rawBL), `"proxy-me.example"`) || !strings.Contains(string(rawBL), `"pool-ep-default"`) {
		t.Fatalf("blacklist+direct should route proxy-me.example via pool-ep-default")
	}

	// 5. CompileFingerprint responds to FinalAction and primary/backup direct DNS, ignores 3rd direct candidate.
	fpBase, err := CompileFingerprint(cfg, rulesDir)
	if err != nil {
		t.Fatal(err)
	}
	cfg3rd := cfg.Clone()
	cfg3rd.DNS.DirectDNSList = append(cfg3rd.DNS.DirectDNSList, "114.114.114.114")
	fp3rd, err := CompileFingerprint(cfg3rd, rulesDir)
	if err != nil {
		t.Fatal(err)
	}
	if fpBase != fp3rd {
		t.Fatalf("adding 3rd direct DNS candidate (not primary or 1st backup) should not change compile fingerprint")
	}
	cfgBackupChanged := cfg.Clone()
	cfgBackupChanged.DNS.DirectDNSList = []string{"223.5.5.5", "119.29.29.29", "local"}
	fpBackupChanged, err := CompileFingerprint(cfgBackupChanged, rulesDir)
	if err != nil {
		t.Fatal(err)
	}
	if fpBase == fpBackupChanged {
		t.Fatalf("changing 1st backup direct DNS must change compile fingerprint")
	}
	cfgFinalProxy := cfg.Clone()
	cfgFinalProxy.Routing.FinalAction = config.FinalActionProxy
	fpFinalProxy, err := CompileFingerprint(cfgFinalProxy, rulesDir)
	if err != nil {
		t.Fatal(err)
	}
	if fpBase == fpFinalProxy {
		t.Fatalf("changing routing.final_action must change compile fingerprint")
	}

	// 6. H1 fail-safe: bypass_cn + final_action=direct MUST safely fall back to proxy when overseas rule-sets are missing.
	emptyRulesDir := t.TempDir()
	rawMissing, metaMissing, err := Compile(CompileOptions{
		Config:      cfg,
		RulesDir:    emptyRulesDir,
		ClashAddr:   "127.0.0.1:19090",
		ClashSecret: "sec",
	})
	if err != nil {
		t.Fatalf("Compile with missing rules failed: %v", err)
	}
	if !metaMissing.FinalDirectFallback {
		t.Fatalf("expected FinalDirectFallback=true when geosite-google/geosite-geolocation-!cn are missing under bypass_cn+final_action=direct")
	}
	var docMissing map[string]any
	if err := json.Unmarshal(rawMissing, &docMissing); err != nil {
		t.Fatal(err)
	}
	if gotFinal := docMissing["dns"].(map[string]any)["final"]; gotFinal != TagDNSRemote {
		t.Fatalf("expected dns.final=%s when bypass_cn+final_action=direct degrades safely, got %v", TagDNSRemote, gotFinal)
	}
	missingRouteRules := docMissing["route"].(map[string]any)["rules"].([]any)
	foundFallbackProxyCatchAll := false
	for _, item := range missingRouteRules {
		r := item.(map[string]any)
		inbs, _ := r["inbound"].([]any)
		if r["outbound"] == "pool-ep-default" && len(inbs) == 1 && inbs[0] == EndpointInboundTag("ep-default") && r["rule_set"] == nil && r["domain_suffix"] == nil {
			foundFallbackProxyCatchAll = true
		}
	}
	if !foundFallbackProxyCatchAll {
		t.Fatalf("expected bound endpoint catch-all to degrade safely to pool-ep-default when overseas rule-sets are missing")
	}

	// 7. H2: AutoFailover=false must suppress dns-direct-backup completely; primary=local + public backup must NOT leak geosite-private to public DNS.
	cfgNoFailover := cfg.Clone()
	cfgNoFailover.DNS.AutoFailover = false
	rawNoFailover, _, err := Compile(CompileOptions{
		Config:      cfgNoFailover,
		RulesDir:    rulesDir,
		ClashAddr:   "127.0.0.1:19090",
		ClashSecret: "sec",
	})
	if err != nil {
		t.Fatalf("Compile auto_failover=false failed: %v", err)
	}
	if strings.Contains(string(rawNoFailover), TagDNSDirectBackup) {
		t.Fatalf("auto_failover=false must NOT emit %s server or fallback rules", TagDNSDirectBackup)
	}
	cfgLocalPrimary := cfg.Clone()
	cfgLocalPrimary.DNS.DirectDNS = "local"
	cfgLocalPrimary.DNS.DirectDNSList = []string{"local", "https://223.5.5.5/dns-query"}
	rawLocalPrimary, _, err := Compile(CompileOptions{
		Config:      cfgLocalPrimary,
		RulesDir:    rulesDir,
		ClashAddr:   "127.0.0.1:19090",
		ClashSecret: "sec",
	})
	if err != nil {
		t.Fatalf("Compile local primary + public backup failed: %v", err)
	}
	var docLocalPrimary map[string]any
	if err := json.Unmarshal(rawLocalPrimary, &docLocalPrimary); err != nil {
		t.Fatal(err)
	}
	for _, item := range docLocalPrimary["dns"].(map[string]any)["rules"].([]any) {
		r := item.(map[string]any)
		rs, _ := r["rule_set"].([]any)
		if len(rs) == 1 && rs[0] == RuleGeositePvt {
			if r["action"] == "evaluate" || r["server"] == TagDNSDirectBackup {
				t.Fatalf("geosite-private must NOT fall back to public backup DNS when primary=local, got rule: %v", r)
			}
		}
	}

	// 8. M2: strict split mode with direct DNS backup must NOT carry outer rule_set:["geoip-cn"] onto okRule/nxRule.
	cfgStrict := cfg.Clone()
	cfgStrict.Routing.FinalAction = config.FinalActionProxy
	cfgStrict.DNS.SplitMode = config.DNSSplitStrict
	rawStrict, _, err := Compile(CompileOptions{
		Config:      cfgStrict,
		RulesDir:    rulesDir,
		ClashAddr:   "127.0.0.1:19090",
		ClashSecret: "sec",
	})
	if err != nil {
		t.Fatalf("Compile strict + direct backup failed: %v", err)
	}
	var docStrict map[string]any
	if err := json.Unmarshal(rawStrict, &docStrict); err != nil {
		t.Fatal(err)
	}
	foundStrictOK := false
	for _, item := range docStrict["dns"].(map[string]any)["rules"].([]any) {
		r := item.(map[string]any)
		if r["match_response"] == "eval-dir-strict" && r["action"] == "respond" {
			foundStrictOK = true
			if r["rule_set"] != nil {
				t.Fatalf("M2 regression: eval-dir-strict respond rule must NOT retain outer rule_set matcher: %v", r)
			}
		}
	}
	if !foundStrictOK {
		t.Fatalf("expected eval-dir-strict respond rule in strict mode with direct backup")
	}

	// 9. M3: with direct backup enabled, route rules emit action=resolve before direct catch-all so ordinary direct traffic uses dns.rules backup failover.
	foundResolveBeforeCatchAll := false
	for i := 0; i < len(routeRules)-1; i++ {
		r1 := routeRules[i].(map[string]any)
		r2 := routeRules[i+1].(map[string]any)
		inbs1, _ := r1["inbound"].([]any)
		inbs2, _ := r2["inbound"].([]any)
		if r1["action"] == "resolve" && r1["rule_set"] == nil && len(inbs1) == 1 && inbs1[0] == EndpointInboundTag("ep-default") &&
			r2["action"] == "route" && r2["outbound"] == TagDirect && len(inbs2) == 1 && inbs2[0] == EndpointInboundTag("ep-default") {
			foundResolveBeforeCatchAll = true
		}
	}
	if !foundResolveBeforeCatchAll {
		t.Fatalf("M3: expected action=resolve immediately before final_action=direct catch-all when direct DNS backup is active")
	}
}

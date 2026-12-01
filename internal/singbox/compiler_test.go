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
		if len(meta.LoadedRuleSets) != 3 {
			t.Fatalf("expected 3 rule-sets loaded, got %v", meta.LoadedRuleSets)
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
			if s["tag"] == TagDNSRemote && s["type"] == "https" && s["detour"] == "pool-ep-default" {
				foundRemoteDetour = true
			}
		}
		if !foundRemoteDetour {
			t.Fatalf("mode %s missing remote DoH server detoured via pool-ep-default", mode)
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

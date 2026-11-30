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

		// Verify unmatched catch-all for ep-default routes to pool-ep-default in ALL 3 modes.
		route := doc["route"].(map[string]any)
		rules := route["rules"].([]any)
		foundCatchAll := false
		for _, r := range rules {
			rm := r.(map[string]any)
			inbs, _ := rm["inbound"].([]any)
			if len(inbs) == 1 && inbs[0] == "ep-ep-default" && rm["outbound"] == "pool-ep-default" && rm["domain_suffix"] == nil {
				foundCatchAll = true
			}
		}
		if !foundCatchAll {
			t.Fatalf("mode %s missing unmatched default proxy catch-all for ep-default", mode)
		}
	}
}

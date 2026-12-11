package config

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultConfigValid(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	if len(cfg.Endpoints) != 1 || cfg.Endpoints[0].Port != 23333 || cfg.Endpoints[0].Protocol != ProtocolMixed {
		t.Fatalf("unexpected default endpoint: %+v", cfg.Endpoints)
	}
	if cfg.Routing.Mode != RouteBypassCN {
		t.Fatalf("expected bypass_cn default mode, got %s", cfg.Routing.Mode)
	}
}

func TestConfigValidationCollisions(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Endpoints = append(cfg.Endpoints, Endpoint{
		ID:       "ep-2",
		Name:     "LAN",
		Protocol: ProtocolHTTP,
		Listen:   "0.0.0.0",
		Port:     23333,
		GroupID:  DefaultGroupID,
		Enabled:  true,
	})
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected wildcard port collision error, got nil")
	}

	cfg.Endpoints[1].Port = 23334
	cfg.Endpoints[1].Auth.Enabled = true
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected missing auth username error, got nil")
	}
	cfg.Endpoints[1].Auth.Username = "alice"
	cfg.Endpoints[1].Auth.Password = "pw"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected valid config, got: %v", err)
	}
}

func TestParseAndFormatAnyTLSURI(t *testing.T) {
	raw := "anytls://p%40ss%3A123@hk.example.com:8443/?sni=cdn.example.com&insecure=1&alpn=h2,http/1.1&fp=chrome#HK%20%E9%A6%99%E6%B8%AF"
	n, err := ParseAnyTLSURI(raw)
	if err != nil {
		t.Fatalf("ParseAnyTLSURI failed: %v", err)
	}
	if n.Server != "hk.example.com" || n.Port != 8443 {
		t.Fatalf("unexpected server:port %s:%d", n.Server, n.Port)
	}
	if n.Password != "p@ss:123" {
		t.Fatalf("unexpected password %q", n.Password)
	}
	if n.SNI != "cdn.example.com" || !n.Insecure || n.Fingerprint != "chrome" {
		t.Fatalf("unexpected TLS fields: %+v", n)
	}
	if len(n.ALPN) != 2 || n.ALPN[0] != "h2" {
		t.Fatalf("unexpected ALPN: %+v", n.ALPN)
	}
	if n.Name != "HK 香港" {
		t.Fatalf("unexpected name %q", n.Name)
	}

	// IP SNI must be ignored per AnyTLS URI spec.
	ipURI := "anytls://secret@[2409:8a71:6a00:1953::615]:8964/?sni=127.0.0.1&insecure=1#IPv6"
	n2, err := ParseAnyTLSURI(ipURI)
	if err != nil {
		t.Fatalf("IPv6 URI parse failed: %v", err)
	}
	if n2.SNI != "" {
		t.Fatalf("expected empty SNI when sni is an IP, got %q", n2.SNI)
	}
	if n2.Server != "2409:8a71:6a00:1953::615" || n2.Port != 8964 {
		t.Fatalf("unexpected IPv6 host:port %s:%d", n2.Server, n2.Port)
	}

	// Round-trip format.
	formatted := FormatAnyTLSURI(n)
	n3, err := ParseAnyTLSURI(formatted)
	if err != nil {
		t.Fatalf("round-trip parse failed: %v (uri=%s)", err, formatted)
	}
	if n3.Password != n.Password || n3.Server != n.Server || n3.Port != n.Port || n3.SNI != n.SNI || n3.Name != n.Name {
		t.Fatalf("round-trip mismatch: got %+v want %+v", n3, n)
	}
}

func TestParseNodesInputFormats(t *testing.T) {
	plain := strings.Join([]string{
		"anytls://pw1@n1.example.com/?sni=n1.example.com#N1",
		"anytls://pw2@n2.example.com:8443/?insecure=1#N2",
	}, "\n")
	b64 := base64.StdEncoding.EncodeToString([]byte(plain))

	nodes, err := ParseNodesInput(b64)
	if err != nil || len(nodes) != 2 {
		t.Fatalf("base64 parse failed: len=%d err=%v", len(nodes), err)
	}

	clashYAML := `
proxies:
  - {name: "HK-Inline", type: anytls, server: hk.test, port: 443, password: "abc", sni: "hk.test", skip-cert-verify: true}
  - name: "JP-Block"
    type: anytls
    server: jp.test
    port: 8443
    password: "xyz"
    sni: jp.test
    client-fingerprint: chrome
`
	yamlNodes, err := ParseNodesInput(clashYAML)
	if err != nil || len(yamlNodes) != 2 {
		t.Fatalf("clash YAML parse failed: len=%d err=%v", len(yamlNodes), err)
	}
	if yamlNodes[0].Name != "HK-Inline" || !yamlNodes[0].Insecure || yamlNodes[1].Fingerprint != "chrome" {
		t.Fatalf("unexpected YAML parsed nodes: %+v", yamlNodes)
	}
}

func TestParseRuleLines(t *testing.T) {
	r, err := ParseRuleLines([]string{
		"# comment",
		"domain:example.cn",
		"full:exact.example.com",
		"keyword:openai",
		"regexp:^ads\\..*$",
		"1.1.1.1",
		"10.0.0.0/8",
		"bare.org",
	})
	if err != nil {
		t.Fatalf("ParseRuleLines failed: %v", err)
	}
	if len(r.Domains) != 1 || len(r.DomainSuffixes) != 2 || len(r.DomainKeywords) != 1 || len(r.DomainRegexes) != 1 || len(r.IPCIDRs) != 2 {
		t.Fatalf("unexpected parsed rules: %+v", r)
	}
	if r.IPCIDRs[0] != "1.1.1.1/32" {
		t.Fatalf("expected normalized /32 CIDR, got %s", r.IPCIDRs[0])
	}
	if _, err := ParseRuleLines([]string{"regexp:[unclosed"}); err == nil {
		t.Fatal("expected invalid regex error")
	}
}

func TestStoreAtomicSaveAndPerms(t *testing.T) {
	dir := t.TempDir()
	paths := Paths{
		ConfigDir:  dir,
		ConfigFile: filepath.Join(dir, "config.json"),
		DataDir:    dir,
		BinDir:     filepath.Join(dir, "bin"),
		RulesDir:   filepath.Join(dir, "rules"),
		RuntimeDir: filepath.Join(dir, "runtime"),
	}
	store := NewStore(paths)
	cfg, err := store.Load()
	if err != nil {
		t.Fatalf("initial Load failed: %v", err)
	}
	cfg.Language = "en"
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	info, err := os.Stat(paths.ConfigFile)
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", info.Mode().Perm())
	}
	reloaded, err := store.Load()
	if err != nil || reloaded.Language != "en" {
		t.Fatalf("reloaded mismatch: %+v err=%v", reloaded, err)
	}
}

func TestLegacyNodeIDsAndUngroupedMigration(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Groups = nil
	cfg.Nodes = []Node{
		{ID: "n1", Name: "N1", Server: "1.1.1.1", Port: 443, Password: "p1", Enabled: true},
		{ID: "n2", Name: "N2", Server: "2.2.2.2", Port: 443, Password: "p2", Enabled: true},
		{ID: "n3", Name: "N3", Server: "3.3.3.3", Port: 443, Password: "p3", Enabled: true},
	}
	cfg.Endpoints = []Endpoint{
		{ID: "ep-default", Name: "主力口", Protocol: ProtocolMixed, Listen: "127.0.0.1", Port: 23333, NodeIDs: []string{"n2", "n1"}, Enabled: true},
		{ID: "ep-extra", Name: "备用口", Protocol: ProtocolHTTP, Listen: "127.0.0.1", Port: 23334, NodeIDs: []string{"n3"}, Enabled: true},
	}
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("migrated config invalid: %v", err)
	}
	if cfg.Endpoints[0].GroupID != DefaultGroupID || len(cfg.Endpoints[0].NodeIDs) != 0 {
		t.Fatalf("expected ep-default migrated to default group, got %+v", cfg.Endpoints[0])
	}
	gotDef := cfg.EffectiveEndpointNodeIDs(cfg.Endpoints[0])
	if len(gotDef) != 2 || gotDef[0] != "n2" || gotDef[1] != "n1" {
		t.Fatalf("expected ep-default to preserve legacy order [n2 n1], got %v", gotDef)
	}
	if cfg.Endpoints[1].GroupID == "" || cfg.Endpoints[1].GroupID == DefaultGroupID {
		t.Fatalf("expected ep-extra migrated to its own group, got %+v", cfg.Endpoints[1])
	}
	gotExtra := cfg.EffectiveEndpointNodeIDs(cfg.Endpoints[1])
	if len(gotExtra) != 1 || gotExtra[0] != "n3" {
		t.Fatalf("expected ep-extra queue [n3], got %v", gotExtra)
	}
}

func TestDesktopPopoverConfigNormalization(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Desktop.PopoverShowSwitch = nil
	cfg.Desktop.PopoverShowRouting = nil
	cfg.Desktop.PopoverUsageDays = 99
	cfg.Desktop.PopoverOrder = []string{"usage", "unknown", "usage", "ports"}
	cfg.Desktop.PopoverHidden = []string{"flow", "bogus", "flow"}

	cfg.Normalize()
	if cfg.Desktop.PopoverShowSwitch == nil || !*cfg.Desktop.PopoverShowSwitch {
		t.Fatalf("expected PopoverShowSwitch default true")
	}
	if cfg.Desktop.PopoverShowRouting == nil || !*cfg.Desktop.PopoverShowRouting {
		t.Fatalf("expected PopoverShowRouting default true")
	}
	if cfg.Desktop.PopoverUsageDays != 14 {
		t.Fatalf("expected invalid usage days normalized to 14, got %d", cfg.Desktop.PopoverUsageDays)
	}
	wantOrder := []string{"usage", "ports", "control", "flow"}
	if len(cfg.Desktop.PopoverOrder) != len(wantOrder) {
		t.Fatalf("unexpected order: %v", cfg.Desktop.PopoverOrder)
	}
	for i, w := range wantOrder {
		if cfg.Desktop.PopoverOrder[i] != w {
			t.Fatalf("order[%d]: want %q, got %q (full=%v)", i, w, cfg.Desktop.PopoverOrder[i], cfg.Desktop.PopoverOrder)
		}
	}
	if len(cfg.Desktop.PopoverHidden) != 1 || cfg.Desktop.PopoverHidden[0] != "flow" {
		t.Fatalf("unexpected hidden list: %v", cfg.Desktop.PopoverHidden)
	}
}

func TestLegacyIPv6UpgradeAndUnboundEndpointIsolation(t *testing.T) {
	dir := t.TempDir()
	paths := Paths{
		ConfigDir:  dir,
		ConfigFile: filepath.Join(dir, "config.json"),
		DataDir:    dir,
		BinDir:     filepath.Join(dir, "bin"),
		RulesDir:   filepath.Join(dir, "rules"),
		RuntimeDir: filepath.Join(dir, "runtime"),
	}
	// Simulate a v1.12.0 config with prefer_ipv6 (no ipv6_mode key) and an intentionally unbound port alongside ungrouped nodes.
	raw := `{
  "version": 1,
  "language": "zh",
  "api": {"listen": "127.0.0.1:23330"},
  "dns": {"remote_dns": "https://1.1.1.1/dns-query", "direct_dns": "local", "strategy": "prefer_ipv6"},
  "nodes": [
    {"id": "n1", "name": "N1", "server": "198.51.100.1", "port": 443, "password": "p", "enabled": true}
  ],
  "endpoints": [
    {"id": "ep-empty", "name": "空端口", "protocol": "mixed", "listen": "127.0.0.1", "port": 23339, "node_ids": [], "enabled": true}
  ]
}`
	if err := os.WriteFile(paths.ConfigFile, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := NewStore(paths).Load()
	if err != nil {
		t.Fatalf("Store.Load failed: %v", err)
	}
	if cfg.Routing.IPv6Mode != IPv6ModeAllow {
		t.Fatalf("expected legacy prefer_ipv6 config to preserve ipv6_mode=allow, got %q", cfg.Routing.IPv6Mode)
	}
	ep, ok := cfg.FindEndpoint("ep-empty")
	if !ok {
		t.Fatalf("ep-empty missing")
	}
	if got := cfg.EffectiveEndpointNodeIDs(ep); len(got) != 0 {
		t.Fatalf("intentionally unbound legacy endpoint must stay empty (fail-closed), got %v", got)
	}
}

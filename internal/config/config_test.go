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

package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestFormatAnyTLSURIPreservesPortAndRoundTrip(t *testing.T) {
	orig := Node{
		ID:          "node-1",
		Name:        "日本主力-01",
		Server:      "203.0.113.10",
		Port:        443,
		Password:    "p@ss:word/123",
		SNI:         "edge.example.com",
		Insecure:    true,
		ALPN:        []string{"h2", "http/1.1"},
		Fingerprint: "chrome",
		Enabled:     true,
	}

	uri := FormatAnyTLSURI(orig)
	if !strings.HasPrefix(uri, "anytls://") {
		t.Fatalf("expected anytls:// prefix, got %q", uri)
	}
	if !strings.Contains(uri, "@203.0.113.10:443/") {
		t.Fatalf("expected explicit :443 port in share URI, got %q", uri)
	}
	if !strings.Contains(uri, "sni=edge.example.com") {
		t.Fatalf("expected sni query param in share URI, got %q", uri)
	}

	parsed, err := ParseAnyTLSURI(uri)
	if err != nil {
		t.Fatalf("ParseAnyTLSURI round-trip failed: %v (uri=%q)", err, uri)
	}
	if parsed.Name != orig.Name || parsed.Server != orig.Server || parsed.Port != orig.Port ||
		parsed.Password != orig.Password || parsed.SNI != orig.SNI || !parsed.Insecure ||
		parsed.Fingerprint != orig.Fingerprint || len(parsed.ALPN) != 2 {
		t.Fatalf("round-trip mismatch:\norig=%+v\nparsed=%+v", orig, parsed)
	}
}

func TestExportAndImportFullConfigBackup(t *testing.T) {
	src := DefaultConfig()
	src.API.Listen = "0.0.0.0:29999"
	src.API.Token = "src-secret-token"
	src.API.WebUsername = "srcadmin"
	src.API.WebPassword = "src-password"
	src.Updates.CoreBinaryPath = "/custom/src/sing-box"
	src.Groups = []NodeGroup{{ID: "grp-jp", Name: "日本"}}
	src.Nodes = []Node{
		{
			ID:          "node-jp-1",
			Name:        "JP-01",
			GroupID:     "grp-jp",
			CountryCode: "JP",
			Server:      "198.51.100.1",
			Port:        8443,
			Password:    "node-secret-1",
			SNI:         "jp.example.com",
			Enabled:     true,
		},
	}
	src.Endpoints[0].GroupID = "grp-jp"
	src.Endpoints[0].Auth = AuthConfig{Enabled: true, Username: "u1", Password: "ep-secret-password"}
	src.Routing.Mode = RouteWhitelist
	src.Routing.Whitelist = []string{"domain:corp.internal"}
	src.DNS.RemoteDNS = "https://8.8.8.8/dns-query"

	env := ExportFullBackup(src, "1.9.0")
	if env.Format != BackupFormat || env.Scope != BackupScopeAll || env.Config == nil {
		t.Fatalf("unexpected backup envelope: %+v", env)
	}
	if env.Config.API.Token != "" || env.Config.API.WebPassword != "" || env.Config.API.WebPasswordHash != "" || env.Config.Updates.CoreBinaryPath != "" {
		t.Fatalf("host-local secrets/paths must be stripped on full export: api=%+v core=%q", env.Config.API, env.Config.Updates.CoreBinaryPath)
	}
	if env.Config.Nodes[0].Password != "node-secret-1" || env.Config.Endpoints[0].Auth.Password != "ep-secret-password" {
		t.Fatalf("node and endpoint auth passwords must be preserved for migration")
	}

	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}

	dst := DefaultConfig()
	dst.API.Listen = "127.0.0.1:23330"
	dst.API.Token = "dst-local-token"
	dst.API.WebUsername = "dstadmin"
	dst.API.WebPassword = "dst-local-pass"
	dst.Updates.CoreBinaryPath = "/opt/dst/sing-box"
	dst.Desktop.HideMenuBarIcon = true

	applied, sum, err := ApplyBackupImport(dst, BackupScopeAll, "", raw, false)
	if err != nil {
		t.Fatalf("ApplyBackupImport(all) failed: %v", err)
	}
	if sum.ImportedGroups != 1 || sum.ImportedNodes != 1 || sum.ImportedEndpoints != 1 {
		t.Fatalf("unexpected import summary: %+v", sum)
	}
	// Target host API & CoreBinaryPath must stay intact.
	if applied.API.Listen != "127.0.0.1:23330" || applied.API.Token != "dst-local-token" || applied.API.WebPassword != "" ||
		applied.API.WebUsername != "dstadmin" || !VerifyPassword(applied.API.WebPasswordHash, "dst-local-pass") {
		t.Fatalf("target host API config was overwritten: %+v", applied.API)
	}
	if applied.Updates.CoreBinaryPath != "/opt/dst/sing-box" {
		t.Fatalf("target host CoreBinaryPath was overwritten: %q", applied.Updates.CoreBinaryPath)
	}
	if applied.Routing.Mode != RouteWhitelist || applied.DNS.RemoteDNS != "https://8.8.8.8/dns-query" || applied.Nodes[0].CountryCode != "JP" {
		t.Fatalf("imported settings not applied cleanly: routing=%+v dns=%+v node=%+v", applied.Routing, applied.DNS, applied.Nodes[0])
	}

	// External web client import must NOT alter target host desktop chrome settings.
	appliedWeb, _, err := ApplyBackupImport(dst, BackupScopeAll, "", raw, true)
	if err != nil {
		t.Fatalf("ApplyBackupImport(all, externalWeb) failed: %v", err)
	}
	if !appliedWeb.Desktop.HideMenuBarIcon {
		t.Fatalf("expected external web import to preserve target desktop settings")
	}

	// Raw config.json import must also work.
	rawCfg, _ := json.Marshal(src)
	if _, _, err := ApplyBackupImport(dst, BackupScopeAll, "", rawCfg, false); err != nil {
		t.Fatalf("raw config.json full import failed: %v", err)
	}

	// Nodes-only backup must be rejected for scope=all with clear error.
	nodesRaw, _ := json.Marshal(ExportNodesBackup(src, "1.9.0"))
	if _, _, err := ApplyBackupImport(dst, BackupScopeAll, "", nodesRaw, false); err == nil {
		t.Fatalf("expected error importing nodes-only backup with scope=all")
	}

	// Redacted config (missing node passwords) must be rejected.
	redactedRaw, _ := json.Marshal(src.Redacted())
	if _, _, err := ApplyBackupImport(dst, BackupScopeAll, "", redactedRaw, false); err == nil {
		t.Fatalf("expected error importing redacted config without passwords")
	}
}

func TestExportAndImportNodesOnlyBackup(t *testing.T) {
	src := DefaultConfig()
	src.Groups = []NodeGroup{{ID: "grp-hk", Name: "香港"}}
	src.Nodes = []Node{
		{ID: "n-hk-1", Name: "HK-1", GroupID: "grp-hk", CountryCode: "HK", Server: "198.51.100.10", Port: 443, Password: "p1", SNI: "hk1.example.com", Enabled: true},
		{ID: "n-us-1", Name: "US-1", CountryCode: "US", Server: "198.51.100.20", Port: 8443, Password: "p2", SNI: "us1.example.com", Enabled: true},
	}

	nodesEnv := ExportNodesBackup(src, "1.9.0")
	// n-us-1 had empty GroupID so Normalize assigns it to grp-default alongside grp-hk.
	if nodesEnv.Scope != BackupScopeNodes || len(nodesEnv.Nodes) != 2 || len(nodesEnv.Groups) != 2 || len(nodesEnv.URIs) != 2 {
		t.Fatalf("unexpected nodes backup: %+v", nodesEnv)
	}
	rawNodes, _ := json.Marshal(nodesEnv)

	// Target already has HK-1 (duplicate by server/port/password/sni) plus its own SG-1 bound to ep-default.
	dst := DefaultConfig()
	dst.Groups = []NodeGroup{{ID: "existing-hk", Name: "香港"}}
	dst.Nodes = []Node{
		{ID: "local-hk", Name: "HK-Local", GroupID: "existing-hk", Server: "198.51.100.10", Port: 443, Password: "p1", SNI: "hk1.example.com", Enabled: true},
		{ID: "local-sg", Name: "SG-Local", Server: "203.0.113.5", Port: 443, Password: "psg", Enabled: true},
	}
	dst.Endpoints[0].NodeIDs = []string{"local-sg"}

	// 1. Merge mode: dedupes HK-1, imports US-1, keeps local-sg and endpoint binding intact.
	merged, sumMerge, err := ApplyBackupImport(dst, BackupScopeNodes, ImportModeMerge, rawNodes, false)
	if err != nil {
		t.Fatalf("nodes merge import failed: %v", err)
	}
	if sumMerge.ImportedNodes != 1 || sumMerge.SkippedDuplicates != 1 || sumMerge.TotalNodes != 3 {
		t.Fatalf("unexpected merge summary: %+v", sumMerge)
	}
	gotQueue := merged.EffectiveEndpointNodeIDs(merged.Endpoints[0])
	if len(gotQueue) == 0 || gotQueue[0] != "local-sg" {
		t.Fatalf("merge must preserve existing endpoint primary node local-sg: %+v", gotQueue)
	}

	// 2. Replace mode: replaces all nodes & groups and reconciles dangling endpoint bindings cleanly.
	replaced, sumRep, err := ApplyBackupImport(dst, BackupScopeNodes, ImportModeReplace, rawNodes, false)
	if err != nil {
		t.Fatalf("nodes replace import failed: %v", err)
	}
	if sumRep.ImportedNodes != 2 || sumRep.TotalNodes != 2 || sumRep.TotalGroups != 2 {
		t.Fatalf("unexpected replace summary: %+v", sumRep)
	}
	if len(replaced.Endpoints[0].NodeIDs) != 0 {
		t.Fatalf("replace must remove dangling node IDs from endpoint bindings, got %+v", replaced.Endpoints[0].NodeIDs)
	}
	if err := replaced.Validate(); err != nil {
		t.Fatalf("replaced config failed Validate(): %v", err)
	}

	// 3. ExportNodesURIs + import from plain anytls:// text.
	uriText := ExportNodesURIs(src)
	fromURI, sumURI, err := ApplyBackupImport(DefaultConfig(), BackupScopeNodes, ImportModeMerge, []byte(uriText), false)
	if err != nil {
		t.Fatalf("URI text nodes import failed: %v", err)
	}
	if sumURI.ImportedNodes != 2 || len(fromURI.Nodes) != 2 {
		t.Fatalf("unexpected URI import result: sum=%+v nodes=%d", sumURI, len(fromURI.Nodes))
	}
}

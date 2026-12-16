package singbox

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/6667084/HS-PRX/internal/config"
)

func TestCompileTUNInboundAndLoopbackSafety(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Nodes = []config.Node{
		{
			ID:       "n1",
			Name:     "HK-1",
			GroupID:  config.DefaultGroupID,
			Server:   "prx.example.com",
			Port:     443,
			Password: "demo-password",
			Enabled:  true,
		},
	}
	cfg.TUN.Enabled = true
	cfg.DNS.HijackDNS = false // Even with proxy-port hijack off, TUN must still hijack port 53 DNS.
	cfg.Normalize()

	raw, meta, err := Compile(CompileOptions{
		Config:      cfg,
		ClashAddr:   "127.0.0.1:19090",
		ClashSecret: "sec",
	})
	if err != nil {
		t.Fatalf("Compile with TUN failed: %v", err)
	}
	if !meta.TUNActive || meta.TUNEndpointID != "ep-default" {
		t.Fatalf("unexpected TUN meta: %+v", meta)
	}

	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal compiled json: %v", err)
	}
	inbounds, _ := doc["inbounds"].([]any)
	foundTUN := false
	for _, item := range inbounds {
		m, _ := item.(map[string]any)
		if m["type"] == "tun" && m["tag"] == TagTunIn {
			foundTUN = true
			if m["auto_route"] != true || m["strict_route"] != true {
				t.Fatalf("expected auto_route & strict_route true, got %+v", m)
			}
			addrs, _ := m["address"].([]any)
			if len(addrs) != 1 || addrs[0] != config.DefaultTUNAddress {
				t.Fatalf("unexpected TUN addresses: %+v", addrs)
			}
		}
	}
	if !foundTUN {
		t.Fatalf("compiled config missing tun inbound")
	}
	routeObj, _ := doc["route"].(map[string]any)
	if routeObj["auto_detect_interface"] != true {
		t.Fatalf("expected route.auto_detect_interface=true when TUN is active")
	}
	if !strings.Contains(string(raw), `"hijack-dns"`) {
		t.Fatalf("expected TUN mode to always emit hijack-dns rule")
	}
}

func TestCompileTUNRefusesUnboundHostLockout(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.TUN.Enabled = true
	cfg.Normalize()

	if _, _, err := Compile(CompileOptions{Config: cfg}); err == nil {
		t.Fatalf("expected Compile to refuse enabling TUN when no enabled endpoint has bound nodes")
	}
}

func TestCoreSelectionCommitAndQuarantine(t *testing.T) {
	rt := t.TempDir()
	if err := CommitCoreSelection(rt, "1.14.6"); err != nil {
		t.Fatalf("commit 1.14.6: %v", err)
	}
	if err := CommitCoreSelection(rt, "1.14.7"); err != nil {
		t.Fatalf("commit 1.14.7: %v", err)
	}
	sel := LoadCoreSelection(rt)
	if sel.ActiveVersion != "1.14.7" || sel.RollbackVersion != "1.14.6" {
		t.Fatalf("unexpected selection after commit: %+v", sel)
	}
	if err := QuarantineCoreVersion(rt, "1.14.7", "startup crash"); err != nil {
		t.Fatalf("quarantine 1.14.7: %v", err)
	}
	sel = LoadCoreSelection(rt)
	if !sel.IsVersionQuarantined("1.14.7") {
		t.Fatalf("expected 1.14.7 quarantined")
	}
	if sel.ActiveVersion != "1.14.6" {
		t.Fatalf("expected active version to fall back to 1.14.6, got %q", sel.ActiveVersion)
	}
}

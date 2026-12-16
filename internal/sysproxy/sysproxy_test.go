package sysproxy

import (
	"errors"
	"strings"
	"testing"

	"github.com/6667084/HS-PRX/internal/config"
)

type fakeBackend struct {
	state   osProxyState
	readErr error
}

func (f *fakeBackend) Supported() bool { return true }
func (f *fakeBackend) Read() (osProxyState, error) {
	if f.readErr != nil {
		return osProxyState{}, f.readErr
	}
	return f.state, nil
}
func (f *fakeBackend) Write(s osProxyState) error { f.state = s; return nil }

func TestApplyRestoreAndBackupPreservation(t *testing.T) {
	rt := t.TempDir()
	be := &fakeBackend{
		state: osProxyState{
			ProxyEnable:   1,
			ProxyServer:   "10.0.0.5:8080",
			ProxyOverride: "corp.local;<local>",
			HasServer:     true,
			HasOverride:   true,
		},
	}
	mgr := newManagerWithBackend(rt, be)

	// First apply saves original backup.
	if err := mgr.Apply("ep-default", "127.0.0.1:23333", []string{"intranet.local"}); err != nil {
		t.Fatalf("first Apply: %v", err)
	}
	if be.state.ProxyEnable != 1 || be.state.ProxyServer != "127.0.0.1:23333" {
		t.Fatalf("unexpected written state: %+v", be.state)
	}
	if !strings.Contains(be.state.ProxyOverride, "127.*") || !strings.Contains(be.state.ProxyOverride, "intranet.local") {
		t.Fatalf("unexpected bypass list: %q", be.state.ProxyOverride)
	}

	// Second apply (port change) MUST NOT overwrite original pre-takeover backup.
	if err := mgr.Apply("ep-2", "127.0.0.1:23334", nil); err != nil {
		t.Fatalf("second Apply: %v", err)
	}
	if be.state.ProxyServer != "127.0.0.1:23334" {
		t.Fatalf("expected updated proxy server, got %q", be.state.ProxyServer)
	}

	// Restore returns to original 10.0.0.5:8080!
	if err := mgr.Restore(); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if be.state.ProxyEnable != 1 || be.state.ProxyServer != "10.0.0.5:8080" || be.state.ProxyOverride != "corp.local;<local>" {
		t.Fatalf("original state not restored: %+v", be.state)
	}
}

func TestRestoreDoesNotClobberUserExternalOverride(t *testing.T) {
	rt := t.TempDir()
	be := &fakeBackend{state: osProxyState{ProxyEnable: 0}}
	mgr := newManagerWithBackend(rt, be)

	if err := mgr.Apply("ep-default", "127.0.0.1:23333", nil); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	// User manually switched Windows proxy to another app while HS-PRX was running.
	be.state = osProxyState{ProxyEnable: 1, ProxyServer: "127.0.0.1:7890", HasServer: true}

	if err := mgr.Restore(); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if be.state.ProxyServer != "127.0.0.1:7890" {
		t.Fatalf("Restore clobbered user's external proxy choice: %+v", be.state)
	}
}

func TestRestoreRespectsManualDisableAndKeepsBackupOnReadError(t *testing.T) {
	rt := t.TempDir()
	// Pre-HS-PRX state had an old corporate proxy enabled.
	be := &fakeBackend{state: osProxyState{ProxyEnable: 1, ProxyServer: "10.0.0.5:8080", HasServer: true}}
	mgr := newManagerWithBackend(rt, be)

	if err := mgr.Apply("ep-default", "127.0.0.1:23333", nil); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	// 1. Read error during Restore MUST fail and preserve backup without blindly writing.
	be.readErr = errors.New("registry temporarily unavailable")
	if err := mgr.Restore(); err == nil {
		t.Fatalf("expected Restore error when Read fails")
	}
	if _, hasBackup := mgr.readBackupLocked(); !hasBackup {
		t.Fatalf("expected backup preserved after Read failure")
	}

	// 2. If user manually turned off system proxy (ProxyEnable=0), normal Restore must NOT re-enable 10.0.0.5:8080.
	be.readErr = nil
	be.state = osProxyState{ProxyEnable: 0, ProxyServer: "127.0.0.1:23333", HasServer: true}
	if err := mgr.Restore(); err != nil {
		t.Fatalf("Restore after manual disable: %v", err)
	}
	if be.state.ProxyEnable != 0 {
		t.Fatalf("Restore unexpectedly re-enabled old proxy after user disabled it: %+v", be.state)
	}
}

func TestRecoverStaleAfterCrash(t *testing.T) {
	rt := t.TempDir()
	be := &fakeBackend{state: osProxyState{ProxyEnable: 0}}

	// Simulate crashed process leaving backup + registry pointing to HS-PRX.
	crashed := newManagerWithBackend(rt, be)
	if err := crashed.Apply("ep-default", "127.0.0.1:23333", nil); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	// New manager starts up and detects stale takeover.
	fresh := newManagerWithBackend(rt, be)
	if st := fresh.Status(); !st.StaleDetected {
		t.Fatalf("expected StaleDetected=true, got %+v", st)
	}
	recovered, err := fresh.RecoverStale()
	if err != nil || !recovered {
		t.Fatalf("RecoverStale = (%v, %v), want (true, nil)", recovered, err)
	}
	if be.state.ProxyEnable != 0 {
		t.Fatalf("expected stale proxy disabled, got %+v", be.state)
	}
}

func TestResolveTargetEndpointValidation(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Normalize()
	id, addr, err := ResolveTargetEndpoint(cfg)
	if err != nil || id != "ep-default" || addr != "127.0.0.1:23333" {
		t.Fatalf("unexpected default resolve: (%q, %q, %v)", id, addr, err)
	}

	// Pure socks5 should be rejected.
	cfg.Endpoints[0].Protocol = config.ProtocolSOCKS5
	if _, _, err := ResolveTargetEndpoint(cfg); err == nil {
		t.Fatalf("expected error for pure socks5 endpoint")
	}

	// Authenticated endpoint should be rejected for WinINet registry proxy.
	cfg.Endpoints[0].Protocol = config.ProtocolMixed
	cfg.Endpoints[0].Auth = config.AuthConfig{Enabled: true, Username: "u", Password: "p"}
	if _, _, err := ResolveTargetEndpoint(cfg); err == nil {
		t.Fatalf("expected error for authenticated endpoint")
	}
}

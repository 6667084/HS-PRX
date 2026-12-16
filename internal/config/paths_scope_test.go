package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestResolvePathsForScopeRespectsEnvOverrides(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "cfg")
	dataDir := filepath.Join(dir, "data")
	t.Setenv("HS_PRX_CONFIG_DIR", cfgDir)
	t.Setenv("HS_PRX_DATA_DIR", dataDir)

	for _, scope := range []string{ScopeAuto, ScopeUser, ScopeSystem} {
		p, err := ResolvePathsForScope(scope)
		if err != nil {
			t.Fatalf("ResolvePathsForScope(%q): %v", scope, err)
		}
		if p.ConfigDir != cfgDir || p.DataDir != dataDir {
			t.Fatalf("scope %q ignored env override: got (%s, %s)", scope, p.ConfigDir, p.DataDir)
		}
	}
}

func TestResolvePathsForSystemScope(t *testing.T) {
	t.Setenv("HS_PRX_CONFIG_DIR", "")
	t.Setenv("HS_PRX_DATA_DIR", "")
	root := t.TempDir()
	oldCfg, oldData := SystemConfigDir, SystemDataDir
	t.Cleanup(func() {
		SystemConfigDir, SystemDataDir = oldCfg, oldData
	})
	SystemConfigDir = filepath.Join(root, "sys-cfg")
	SystemDataDir = filepath.Join(root, "sys-data")

	p, err := ResolvePathsForScope(ScopeSystem)
	if err != nil {
		t.Fatalf("ResolvePathsForScope(system): %v", err)
	}
	if !IsSystemPaths(p) {
		t.Fatalf("expected IsSystemPaths=true for %+v", p)
	}
}

func TestSystemProxyAndTUNConfigValidation(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	if cfg.TUN.InterfaceName != DefaultTUNInterfaceName || cfg.TUN.MTU != DefaultTUNMTU || cfg.TUN.Stack != TUNStackMixed {
		t.Fatalf("unexpected TUN defaults: %+v", cfg.TUN)
	}
	if !cfg.TUN.AutoRouteEnabled() || !cfg.TUN.StrictRouteEnabled() {
		t.Fatalf("expected auto_route and strict_route true by default")
	}

	// Bad TUN stack
	bad := cfg.Clone()
	bad.TUN.Stack = "invalid"
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "TUN") {
		t.Fatalf("expected TUN stack validation error, got %v", err)
	}

	// Bad TUN CIDR
	bad = cfg.Clone()
	bad.TUN.Address = "not-a-cidr"
	if err := bad.Validate(); err == nil {
		t.Fatalf("expected TUN address validation error")
	}

	// Bad TUN endpoint reference
	bad = cfg.Clone()
	bad.TUN.EndpointID = "ep-nonexistent"
	if err := bad.Validate(); err == nil {
		t.Fatalf("expected TUN endpoint reference error")
	}

	// Bad SystemProxy endpoint reference
	bad = cfg.Clone()
	bad.SystemProxy.EndpointID = "ep-missing"
	if err := bad.Validate(); err == nil {
		t.Fatalf("expected system_proxy endpoint reference error")
	}

	// Clone deep-copies SystemProxy.Bypass and TUN bool pointers.
	cfg.SystemProxy.Bypass = []string{"corp.internal"}
	cloned := cfg.Clone()
	cloned.SystemProxy.Bypass[0] = "mutated"
	*cloned.TUN.StrictRoute = false
	if cfg.SystemProxy.Bypass[0] != "corp.internal" {
		t.Fatalf("SystemProxy.Bypass was not deep-copied")
	}
	if !cfg.TUN.StrictRouteEnabled() {
		t.Fatalf("TUN.StrictRoute was not deep-copied")
	}
}

package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/daemon"
)

func captureRun(t *testing.T, env map[string]string, args ...string) (int, string, string) {
	t.Helper()
	for k, v := range env {
		t.Setenv(k, v)
	}
	origOut, origErr := os.Stdout, os.Stderr
	rOut, wOut, _ := os.Pipe()
	rErr, wErr, _ := os.Pipe()
	os.Stdout, os.Stderr = wOut, wErr

	code := run(args)

	_ = wOut.Close()
	_ = wErr.Close()
	os.Stdout, os.Stderr = origOut, origErr

	outBytes, _ := io.ReadAll(rOut)
	errBytes, _ := io.ReadAll(rErr)
	return code, string(outBytes), string(errBytes)
}

func TestCLIEndToEndOfflineAndJSON(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{
		"HS_PRX_CONFIG_DIR": filepath.Join(dir, "cfg"),
		"HS_PRX_DATA_DIR":   filepath.Join(dir, "data"),
	}

	// 1. Version JSON (also confirm macOS LaunchServices -psn_* arg is safely ignored)
	code, out, errOut := captureRun(t, env, "-psn_0_123456", "version", "--json")
	if code != 0 {
		t.Fatalf("version failed: code=%d err=%s", code, errOut)
	}
	var ver map[string]string
	if err := json.Unmarshal([]byte(out), &ver); err != nil || ver["version"] == "" {
		t.Fatalf("invalid version json: %s", out)
	}

	// 2. Import node with flag AFTER positional argument (README pattern!)
	uri := "anytls://secret@hk1.example.com:443/?sni=hk1.example.com#HK-01"
	code, out, errOut = captureRun(t, env, "node", "import", uri, "--bind", "ep-default", "--json")
	if code != 0 {
		t.Fatalf("node import failed: code=%d out=%s err=%s", code, out, errOut)
	}
	var imp struct {
		Count int           `json:"count"`
		Nodes []config.Node `json:"nodes"`
	}
	if err := json.Unmarshal([]byte(out), &imp); err != nil || imp.Count != 1 {
		t.Fatalf("unexpected import JSON: %s", out)
	}
	if imp.Nodes[0].Password != "" {
		t.Fatalf("CLI JSON output must redact password")
	}

	// Verify node actually bound to ep-default.
	code, out, errOut = captureRun(t, env, "port", "ls", "--json")
	if code != 0 || !strings.Contains(out, imp.Nodes[0].ID) {
		t.Fatalf("expected node %s bound to ep-default: code=%d out=%s err=%s", imp.Nodes[0].ID, code, out, errOut)
	}

	// 3. Port customization (LAN listen + auth)
	code, out, errOut = captureRun(t, env, "port", "set", "ep-default", "--listen", "0.0.0.0", "--port", "23333", "--auth-user", "admin", "--auth-pass", "pw123", "--json")
	if code != 0 || !strings.Contains(out, `"0.0.0.0"`) || !strings.Contains(out, `"admin"`) {
		t.Fatalf("port set failed: code=%d out=%s err=%s", code, out, errOut)
	}

	// 4. Routing mode + rule additions
	code, _, errOut = captureRun(t, env, "routing", "mode", "whitelist", "--json")
	if code != 0 {
		t.Fatalf("routing mode failed: %s", errOut)
	}
	code, _, errOut = captureRun(t, env, "routing", "add", "whitelist", "domain:cn.example.com", "--json")
	if code != 0 {
		t.Fatalf("routing add failed: %s", errOut)
	}

	// 5. Independent core & rules auto-update switches
	code, out, errOut = captureRun(t, env, "update", "core", "--auto", "on", "--interval", "12", "--json")
	if code != 0 || !strings.Contains(out, `"core_auto_update": true`) {
		t.Fatalf("update core auto failed: code=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = captureRun(t, env, "update", "rules", "--auto", "off", "--json")
	if code != 0 || !strings.Contains(out, `"rules_auto_update": false`) || !strings.Contains(out, `"core_auto_update": true`) {
		t.Fatalf("update rules auto must remain independent of core: code=%d out=%s err=%s", code, out, errOut)
	}

	// 6. Verify mutations actually persisted inside the isolated temp config dir (never leaking to host 127.0.0.1:23330!).
	isoCfgPath := filepath.Join(dir, "cfg", "config.json")
	isoRaw, err := os.ReadFile(isoCfgPath)
	if err != nil {
		t.Fatalf("expected isolated config.json at %s (CLI must never touch host daemon): %v", isoCfgPath, err)
	}
	if !strings.Contains(string(isoRaw), "hk1.example.com") || !strings.Contains(string(isoRaw), "domain:cn.example.com") {
		t.Fatalf("expected isolated config.json to contain test mutations")
	}

	// 7. Config export & import CLI subcommands in isolated environment.
	allBackupFile := filepath.Join(dir, "all-backup.json")
	code, _, errOut = captureRun(t, env, "config", "export", "--scope", "all", "-o", allBackupFile, "--json")
	if code != 0 {
		t.Fatalf("config export all failed: code=%d err=%s", code, errOut)
	}
	nodesBackupFile := filepath.Join(dir, "nodes-backup.json")
	code, _, errOut = captureRun(t, env, "config", "export", "--scope", "nodes", "-o", nodesBackupFile, "--json")
	if code != 0 {
		t.Fatalf("config export nodes failed: code=%d err=%s", code, errOut)
	}

	// Import into a brand-new isolated directory to verify clean cross-device migration.
	dir2 := t.TempDir()
	env2 := map[string]string{
		"HS_PRX_CONFIG_DIR": filepath.Join(dir2, "cfg"),
		"HS_PRX_DATA_DIR":   filepath.Join(dir2, "data"),
	}
	code, out, errOut = captureRun(t, env2, "config", "import", "--scope", "all", allBackupFile, "--json")
	if code != 0 || !strings.Contains(out, `"imported_nodes": 1`) {
		t.Fatalf("config import all failed: code=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = captureRun(t, env2, "config", "import", "--scope", "nodes", "--mode", "merge", nodesBackupFile, "--json")
	if code != 0 || !strings.Contains(out, `"skipped_duplicates": 1`) {
		t.Fatalf("config import nodes merge dedupe failed: code=%d out=%s err=%s", code, out, errOut)
	}
}

func TestStartOrAttachRuntimeWaitsThroughTransientRestartLock(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HS_PRX_CONFIG_DIR", filepath.Join(dir, "cfg"))
	t.Setenv("HS_PRX_DATA_DIR", filepath.Join(dir, "data"))

	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}

	// Simulate an exiting background daemon that closed HTTP first and still holds hs-prx.lock for ~600ms.
	heldLock, err := daemon.AcquireInstanceLock(paths.RuntimeDir)
	if err != nil {
		t.Fatalf("AcquireInstanceLock failed: %v", err)
	}
	go func() {
		time.Sleep(600 * time.Millisecond)
		heldLock.Release()
	}()

	ctx := &cliContext{
		paths: paths,
		store: config.NewStore(paths),
	}
	lock, eng, srv, uiURL, attached, err := startOrAttachRuntime(ctx, "127.0.0.1:0", true)
	if err != nil {
		t.Fatalf("startOrAttachRuntime should wait through transient restart lock instead of failing: %v", err)
	}
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if srv != nil {
			_ = srv.Shutdown(shutCtx)
		}
		if eng != nil {
			_ = eng.Shutdown()
		}
		if lock != nil {
			lock.Release()
		}
	}()
	if attached || uiURL == "" {
		t.Fatalf("expected clean standalone takeover after lock release, got attached=%v uiURL=%q", attached, uiURL)
	}
}

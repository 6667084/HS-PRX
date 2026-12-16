//go:build !windows

package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
)

func buildFakeAppReleaseTarGz(t *testing.T, ver string) []byte {
	t.Helper()
	script := fmt.Sprintf("#!/bin/sh\necho \"hs-prx %s (%s/%s, desktop)\"\n", ver, runtime.GOOS, runtime.GOARCH)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)

	addFile := func(name string, content []byte, mode int64) {
		hdr := &tar.Header{
			Name: name,
			Mode: mode,
			Size: int64(len(content)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatal(err)
		}
	}

	if runtime.GOOS == "darwin" {
		addFile("HS-PRX.app/Contents/Info.plist", []byte("<plist>"+ver+"</plist>"), 0o644)
		addFile("HS-PRX.app/Contents/MacOS/hs-prx", []byte(script), 0o755)
	} else {
		addFile("hs-prx", []byte(script), 0o755)
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func TestAppSelfUpdateCheckVerifyAndAtomicInstall(t *testing.T) {
	root := t.TempDir()
	paths := config.Paths{
		ConfigDir:  filepath.Join(root, "cfg"),
		ConfigFile: filepath.Join(root, "cfg", "config.json"),
		DataDir:    filepath.Join(root, "data"),
		BinDir:     filepath.Join(root, "data", "bin"),
		RulesDir:   filepath.Join(root, "data", "rules"),
		RuntimeDir: filepath.Join(root, "data", "runtime"),
		StateFile:  filepath.Join(root, "data", "updater-state.json"),
	}

	var installTarget string
	if runtime.GOOS == "darwin" {
		installTarget = filepath.Join(root, "Apps", "HS-PRX.app")
		if err := os.MkdirAll(filepath.Join(installTarget, "Contents", "MacOS"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(installTarget, "Contents", "Info.plist"), []byte("<plist>1.4.0</plist>"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(installTarget, "Contents", "MacOS", "hs-prx"), []byte("#!/bin/sh\necho old\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	} else {
		installTarget = filepath.Join(root, "bin", "hs-prx")
		if err := os.MkdirAll(filepath.Dir(installTarget), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(installTarget, []byte("#!/bin/sh\necho old\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	archive := buildFakeAppReleaseTarGz(t, "1.5.0")
	sum := sha256.Sum256(archive)
	shaHex := hex.EncodeToString(sum[:])

	assetName, err := selectAppAssetName("1.5.0", runtime.GOOS, runtime.GOARCH, "desktop")
	if err != nil {
		t.Fatal(err)
	}

	badChecksum := false
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app-release":
			digest := "sha256:" + shaHex
			if badChecksum {
				digest = "sha256:" + strings.Repeat("0", 64)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v1.5.0",
				"html_url": "https://github.com/6667084/HS-PRX/releases/tag/v1.5.0",
				"assets": []map[string]string{
					{"name": assetName, "browser_download_url": srv.URL + "/dl/" + assetName, "digest": digest},
				},
			})
		case "/dl/" + assetName:
			_, _ = w.Write(archive)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	mgr := NewManager(paths, func() config.Config { return cfg })
	mgr.SetAppInfo("1.4.0", "desktop")
	mgr.SetAppReleaseEndpoint(srv.URL+"/app-release", installTarget)

	// 1. Check detects 1.5.0 > 1.4.0 cleanly.
	chk, err := mgr.CheckAppUpdate(context.Background())
	if err != nil {
		t.Fatalf("CheckAppUpdate failed: %v", err)
	}
	if !chk.HasUpdate || chk.LatestVersion != "1.5.0" || chk.CurrentVersion != "1.4.0" {
		t.Fatalf("unexpected check result: %+v", chk)
	}

	// 2. Corrupted SHA-256 MUST be rejected without mutating installed app!
	badChecksum = true
	if _, err := mgr.UpdateApp(context.Background()); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("expected SHA-256 mismatch rejection, got err=%v", err)
	}

	// 3. Valid SHA-256 installs atomically and verifies new binary version!
	badChecksum = false
	res, err := mgr.UpdateApp(context.Background())
	if err != nil {
		t.Fatalf("UpdateApp failed: %v", err)
	}
	if !res.Updated || res.Version != "1.5.0" || res.TargetPath != installTarget {
		t.Fatalf("unexpected UpdateApp result: %+v", res)
	}

	if runtime.GOOS == "darwin" {
		plist, err := os.ReadFile(filepath.Join(installTarget, "Contents", "Info.plist"))
		if err != nil || !strings.Contains(string(plist), "1.5.0") {
			t.Fatalf("expected updated Info.plist containing 1.5.0, got %q err=%v", string(plist), err)
		}
	} else {
		bin, err := os.ReadFile(installTarget)
		if err != nil || !strings.Contains(string(bin), "1.5.0") {
			t.Fatalf("expected updated binary containing 1.5.0, got %q err=%v", string(bin), err)
		}
	}

	// 4. Subsequent check on 1.5.0 reports up-to-date.
	mgr.SetAppInfo("1.5.0", "desktop")
	res2, err := mgr.UpdateApp(context.Background())
	if err != nil || res2.Updated {
		t.Fatalf("expected idempotent no-op on same version, got res=%+v err=%v", res2, err)
	}
}

func TestServiceManagerDetectionAndRestartExitCode(t *testing.T) {
	if RestartExitCode == 0 {
		t.Fatalf("RestartExitCode must be non-zero so launchd SuccessfulExit=false auto-restarts")
	}

	t.Setenv("INVOCATION_ID", "")
	t.Setenv("XPC_SERVICE_NAME", "")
	if IsManagedByServiceManager() {
		t.Fatalf("expected IsManagedByServiceManager=false with empty env")
	}

	t.Setenv("XPC_SERVICE_NAME", "io.hsprx.daemon")
	if !IsManagedByServiceManager() {
		t.Fatalf("expected IsManagedByServiceManager=true for LaunchDaemon label")
	}
	// Headless serve under LaunchDaemon delegates restart to launchd (returns nil without spawning detached helper).
	if err := SpawnRelaunchHelper("binary", "/nonexistent/hs-prx", []string{"serve", "--daemon"}); err != nil {
		t.Fatalf("expected nil when background serve delegates restart to launchd, got %v", err)
	}

	// User LaunchAgent tray process must NOT be treated as background service manager so desktop GUI
	// always uses the detached relaunch helper and exits 0 cleanly.
	t.Setenv("XPC_SERVICE_NAME", "io.hsprx.tray")
	if IsManagedByServiceManager() {
		t.Fatalf("expected IsManagedByServiceManager=false for LaunchAgent tray label")
	}

	t.Setenv("XPC_SERVICE_NAME", "")
	t.Setenv("INVOCATION_ID", "systemd-unit-123")
	if !IsManagedByServiceManager() {
		t.Fatalf("expected IsManagedByServiceManager=true under systemd INVOCATION_ID")
	}

	if !matchLaunchctlPrintPID("system/io.hsprx.daemon = {\n\tstate = running\n\tpid = 4242\n}\n", 4242) {
		t.Fatalf("expected matchLaunchctlPrintPID to match exact pid line")
	}
	if matchLaunchctlPrintPID("system/io.hsprx.daemon = {\n\tstate = running\n\tpid = 42420\n}\n", 4242) {
		t.Fatalf("matchLaunchctlPrintPID must not prefix-match another PID")
	}
}

func TestRelaunchMarkerAndMacOSRelaunchScript(t *testing.T) {
	rtDir := t.TempDir()
	if HasRecentRelaunchMarker(rtDir, 30*time.Second) {
		t.Fatalf("expected no relaunch marker initially")
	}
	if err := WriteRelaunchMarker(rtDir, 12345, "1.9.1"); err != nil {
		t.Fatalf("WriteRelaunchMarker failed: %v", err)
	}
	if !HasRecentRelaunchMarker(rtDir, 30*time.Second) {
		t.Fatalf("expected HasRecentRelaunchMarker=true immediately after write")
	}
	ClearRelaunchMarker(rtDir)
	if HasRecentRelaunchMarker(rtDir, 30*time.Second) {
		t.Fatalf("expected HasRecentRelaunchMarker=false after clear")
	}

	script := buildMacOSAppRelaunchScript(RelaunchOptions{
		TargetKind:   "macos_app",
		TargetPath:   "/Applications/HS-PRX.app",
		DataDir:      t.TempDir(),
		RuntimeDir:   rtDir,
		WaitPID:      54321,
		ExtraWaitPID: 54300,
	})
	for _, must := range []string{
		"LOCK_FILE=",
		"/usr/bin/open -n",
		"/usr/bin/open -a",
		"lsregister",
		"env -u XPC_SERVICE_NAME -u LAUNCH_JOB_LABEL nohup",
		"wait_new_alive",
	} {
		if !strings.Contains(script, must) {
			t.Fatalf("expected macOS relaunch script to contain %q:\n%s", must, script)
		}
	}
	if shPath, err := exec.LookPath("sh"); err == nil {
		cmd := exec.Command(shPath, "-n")
		cmd.Stdin = strings.NewReader(script)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("generated macOS relaunch script has shell syntax error: %v (%s)", err, string(out))
		}
	}
}

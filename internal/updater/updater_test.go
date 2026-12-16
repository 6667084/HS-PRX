//go:build !windows

package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/singbox"
)

func buildFakeSingboxTarGz(t *testing.T, ver string) []byte {
	t.Helper()
	script := fmt.Sprintf("#!/bin/sh\necho \"sing-box version %s\"\n", ver)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{
		Name: "sing-box-" + ver + "/sing-box",
		Mode: 0o755,
		Size: int64(len(script)),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(script)); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func TestIndependentCoreAndRulesUpdates(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{
		ConfigDir:  dir,
		ConfigFile: filepath.Join(dir, "config.json"),
		DataDir:    dir,
		BinDir:     filepath.Join(dir, "bin"),
		RulesDir:   filepath.Join(dir, "rules"),
		RuntimeDir: filepath.Join(dir, "runtime"),
		StateFile:  filepath.Join(dir, "updater-state.json"),
	}

	tarball := buildFakeSingboxTarGz(t, "1.14.99")
	rulePayload := []byte("SRS-mock-binary-rule-set-v1-0123456789")

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/release":
			asset := fmt.Sprintf("sing-box-1.14.99-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v1.14.99",
				"assets": []map[string]string{
					{"name": asset, "browser_download_url": srv.URL + "/dl/" + asset},
				},
			})
		case "/rules/cn.srs":
			_, _ = w.Write(rulePayload)
		default:
			if filepath.Dir(r.URL.Path) == "/dl" {
				_, _ = w.Write(tarball)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// Isolate from any core installed on the host and start from a pre-1.11 managed core
	// (BinDir/sing-box) that must be adopted, then replaced, under the new name.
	t.Setenv("HS_PRX_BUNDLED_DIR", filepath.Join(dir, "no-bundled"))
	if err := os.MkdirAll(paths.BinDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.BinDir, "sing-box"), []byte("#!/bin/sh\necho \"sing-box version 1.0.0\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := config.DefaultConfig()
	mgr := NewManager(paths, func() config.Config { return cfg })
	mgr.SetEndpoints(srv.URL+"/release", []RuleSource{
		{Filename: "geosite-cn.srs", URL: srv.URL + "/rules/cn.srs"},
	})

	coreCalls := 0
	rulesCalls := 0
	mgr.SetCallbacks(
		func(string) { coreCalls++ },
		func([]string) { rulesCalls++ },
	)

	// 1. Update rules ONLY — core must stay untouched.
	r1, err := mgr.UpdateRules(context.Background())
	if err != nil || !r1.Updated || len(r1.Changed) != 1 || rulesCalls != 1 || coreCalls != 0 {
		t.Fatalf("rules update failed: res=%+v err=%v rulesCalls=%d coreCalls=%d", r1, err, rulesCalls, coreCalls)
	}
	// Second rules update with unchanged SHA-256 -> Updated=false, no callback.
	r2, err := mgr.UpdateRules(context.Background())
	if err != nil || r2.Updated || rulesCalls != 1 {
		t.Fatalf("expected idempotent rules update, got %+v err=%v", r2, err)
	}

	// 2. Update core ONLY — rules stay untouched.
	c1, err := mgr.UpdateCore(context.Background())
	if err != nil || !c1.Updated || c1.Version != "1.14.99" || coreCalls != 1 {
		t.Fatalf("core update failed: res=%+v err=%v coreCalls=%d", c1, err, coreCalls)
	}
	if c1.Path != filepath.Join(paths.BinDir, singbox.CoreBinaryName) {
		t.Fatalf("core must be installed as BinDir/hs-prx-core, got %s", c1.Path)
	}
	if _, err := os.Stat(filepath.Join(paths.BinDir, singbox.CoreBinaryName)); err != nil {
		t.Fatalf("hs-prx-core binary missing after update: %v", err)
	}
	entries, _ := os.ReadDir(paths.BinDir)
	for _, e := range entries {
		if e.Name() != singbox.CoreBinaryName {
			t.Fatalf("unexpected file left in BinDir after core update: %s", e.Name())
		}
	}
	// Idempotent second core update.
	c2, err := mgr.UpdateCore(context.Background())
	if err != nil || c2.Updated || coreCalls != 1 {
		t.Fatalf("expected idempotent core update, got %+v err=%v", c2, err)
	}
}

func TestBundledCoreAndProxyReadyAutoUpdate(t *testing.T) {
	root := t.TempDir()
	bundledDir := filepath.Join(root, "bundled")
	if err := os.MkdirAll(filepath.Join(bundledDir, "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HS_PRX_BUNDLED_DIR", bundledDir)

	// Install bundled sing-box 1.14.6 and 3 valid .srs rules.
	bundledBin := filepath.Join(bundledDir, singbox.CoreBinaryName)
	if err := os.WriteFile(bundledBin, []byte("#!/bin/sh\necho \"sing-box version 1.14.6\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range singbox.BundledRuleFilenames {
		if err := os.WriteFile(filepath.Join(bundledDir, "rules", name), []byte("SRS-bundled-v1-"+name), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	paths := config.Paths{
		ConfigDir:  filepath.Join(root, "cfg"),
		ConfigFile: filepath.Join(root, "cfg", "config.json"),
		DataDir:    filepath.Join(root, "data"),
		BinDir:     filepath.Join(root, "data", "bin"),
		RulesDir:   filepath.Join(root, "data", "rules"),
		RuntimeDir: filepath.Join(root, "data", "runtime"),
		StateFile:  filepath.Join(root, "data", "updater-state.json"),
	}

	// Mock HTTP proxy intercepting non-loopback upstream requests (simulates local sing-box proxy path).
	var latestVer atomic.Value
	latestVer.Store("1.14.6")
	var proxyHits atomic.Int32
	var dlHits atomic.Int32

	tar146 := buildFakeSingboxTarGz(t, "1.14.6")
	tar150 := buildFakeSingboxTarGz(t, "1.15.0")

	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		ver := latestVer.Load().(string)
		switch r.URL.Path {
		case "/release":
			asset := fmt.Sprintf("sing-box-%s-%s-%s.tar.gz", ver, runtime.GOOS, runtime.GOARCH)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v" + ver,
				"assets": []map[string]string{
					{"name": asset, "browser_download_url": "http://updates.hs-prx.test/dl/" + asset},
				},
			})
		case "/dl/sing-box-1.14.6-" + runtime.GOOS + "-" + runtime.GOARCH + ".tar.gz":
			dlHits.Add(1)
			_, _ = w.Write(tar146)
		case "/dl/sing-box-1.15.0-" + runtime.GOOS + "-" + runtime.GOARCH + ".tar.gz":
			dlHits.Add(1)
			_, _ = w.Write(tar150)
		case "/rules/geosite-cn.srs", "/rules/geosite-private.srs", "/rules/geoip-cn.srs":
			_, _ = w.Write([]byte("SRS-remote-v2-" + filepath.Base(r.URL.Path)))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer proxySrv.Close()

	cfg := config.DefaultConfig()
	if !cfg.Updates.CoreAutoUpdate || !cfg.Updates.RulesAutoUpdate {
		t.Fatalf("expected CoreAutoUpdate & RulesAutoUpdate enabled by default")
	}

	mgr := NewManager(paths, func() config.Config { return cfg })
	mgr.proxyTriggerDelay = 0
	mgr.SetEndpoints("http://updates.hs-prx.test/release", []RuleSource{
		{Filename: "geosite-cn.srs", URL: "http://updates.hs-prx.test/rules/geosite-cn.srs"},
		{Filename: "geosite-private.srs", URL: "http://updates.hs-prx.test/rules/geosite-private.srs"},
		{Filename: "geoip-cn.srs", URL: "http://updates.hs-prx.test/rules/geoip-cn.srs"},
	})

	// 1. Fresh install immediately recognizes bundled core & 3 seeded rules.
	st := mgr.State()
	if st.CoreVersion != "1.14.6" || st.CoreSource != singbox.SourceBundled {
		t.Fatalf("expected bundled 1.14.6 on fresh install, got %+v", st)
	}
	if len(st.RulesInstalled) != 3 {
		t.Fatalf("expected 3 seeded rules on fresh install, got %v", st.RulesInstalled)
	}

	// 2. Before any proxy node is online, scheduled due check skips quietly without polluting errors.
	mgr.runDueUpdates(context.Background(), false)
	st = mgr.State()
	if st.CoreError != "" || st.RulesError != "" || proxyHits.Load() != 0 {
		t.Fatalf("expected quiet skip while offline with bundled assets, got state=%+v hits=%d", st, proxyHits.Load())
	}

	// 3. Connect healthy proxy provider & verify bundled 1.14.6 == remote 1.14.6 skips redundant download.
	pURL, _ := url.Parse(proxySrv.URL)
	mgr.SetProxyProvider(func() (*url.URL, bool) { return pURL, true })

	cSame, err := mgr.UpdateCore(context.Background())
	if err != nil {
		t.Fatalf("UpdateCore via proxy (same version): %v", err)
	}
	if cSame.Updated || cSame.Version != "1.14.6" || dlHits.Load() != 0 {
		t.Fatalf("expected no redundant download when bundled == latest, got res=%+v dlHits=%d", cSame, dlHits.Load())
	}

	// 4. Upstream releases 1.15.0 -> NotifyProxyReady automatically updates core & rules via proxy!
	latestVer.Store("1.15.0")
	// Reset checked timestamps so NotifyProxyReady treats both as due.
	mgr.mu.Lock()
	mgr.state.CoreCheckedAt = time.Time{}
	mgr.state.RulesCheckedAt = time.Time{}
	mgr.mu.Unlock()

	coreUpdatedCh := make(chan string, 1)
	rulesUpdatedCh := make(chan []string, 1)
	mgr.SetCallbacks(
		func(v string) { coreUpdatedCh <- v },
		func(ch []string) { rulesUpdatedCh <- ch },
	)

	notifyCtx, notifyCancel := context.WithCancel(context.Background())
	defer notifyCancel()
	mgr.NotifyProxyReady(notifyCtx)

	select {
	case v := <-coreUpdatedCh:
		if v != "1.15.0" {
			t.Fatalf("expected auto-updated core 1.15.0, got %s", v)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for auto core update on proxy ready; state=%+v", mgr.State())
	}

	select {
	case changed := <-rulesUpdatedCh:
		if len(changed) != 3 {
			t.Fatalf("expected 3 rules updated via proxy, got %v", changed)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for auto rules update on proxy ready; state=%+v", mgr.State())
	}

	// Wait for the NotifyProxyReady goroutine's deferred saveState() to finish cleanly before TempDir cleanup.
	waitDeadline := time.Now().Add(2 * time.Second)
	for mgr.proxyTriggerBusy.Load() && time.Now().Before(waitDeadline) {
		time.Sleep(10 * time.Millisecond)
	}

	st = mgr.State()
	if st.CoreVersion != "1.15.0" || st.CoreSource != singbox.SourceManaged {
		t.Fatalf("expected managed 1.15.0 after auto-update, got %+v", st)
	}
	if proxyHits.Load() < 5 || dlHits.Load() != 1 {
		t.Fatalf("expected updates routed via local proxy (hits=%d, dlHits=%d)", proxyHits.Load(), dlHits.Load())
	}
}

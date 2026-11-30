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
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/6667084/HS-PRX/internal/config"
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
	if _, err := os.Stat(filepath.Join(paths.BinDir, "sing-box")); err != nil {
		t.Fatalf("sing-box binary missing after update: %v", err)
	}
	// Idempotent second core update.
	c2, err := mgr.UpdateCore(context.Background())
	if err != nil || c2.Updated || coreCalls != 1 {
		t.Fatalf("expected idempotent core update, got %+v err=%v", c2, err)
	}
}

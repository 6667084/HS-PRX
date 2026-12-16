package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/6667084/HS-PRX/internal/config"
)

func TestDownloadVerifiedWindowsAssetEd25519AndSHA256(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	prevKeys := ReleaseSigningPublicKeysCSV
	ReleaseSigningPublicKeysCSV = hex.EncodeToString(pub)
	t.Cleanup(func() { ReleaseSigningPublicKeysCSV = prevKeys })

	payload := []byte("HS-PRX Windows verified installer payload bytes")
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])

	assetName := "HS-PRX-1.16.0-windows-amd64-setup.exe"
	sumsContent := []byte(fmt.Sprintf("%s  %s\n", hexSum, assetName))
	validSig := SignManifest(sumsContent, priv)

	mode := "valid"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + assetName:
			if mode == "tampered_asset" {
				_, _ = w.Write([]byte("tampered bytes"))
				return
			}
			_, _ = w.Write(payload)
		case "/SHA256SUMS.txt":
			if mode == "dup_sums" {
				_, _ = w.Write([]byte(fmt.Sprintf("%s  %s\n%s  %s\n", hexSum, assetName, hexSum, strings.ToUpper(assetName))))
				return
			}
			_, _ = w.Write(sumsContent)
		case "/SHA256SUMS.txt.sig":
			if mode == "bad_sig" {
				_, _ = w.Write(SignManifest([]byte("other content"), priv))
				return
			}
			_, _ = w.Write(validSig)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	paths := config.Paths{
		ConfigDir:  filepath.Join(dir, "config"),
		DataDir:    filepath.Join(dir, "data"),
		BinDir:     filepath.Join(dir, "data", "bin"),
		RulesDir:   filepath.Join(dir, "data", "rules"),
		RuntimeDir: filepath.Join(dir, "data", "runtime"),
	}
	mgr := NewManager(paths, func() config.Config { return config.DefaultConfig() })
	mgr.httpClient = srv.Client()

	type testAsset = struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Digest             string `json:"digest"`
	}
	baseRel := ghRelease{
		TagName: "v1.16.0",
		Assets: []testAsset{
			{Name: assetName, BrowserDownloadURL: srv.URL + "/" + assetName, Digest: "sha256:" + hexSum},
			{Name: "SHA256SUMS.txt", BrowserDownloadURL: srv.URL + "/SHA256SUMS.txt"},
			{Name: "SHA256SUMS.txt.sig", BrowserDownloadURL: srv.URL + "/SHA256SUMS.txt.sig"},
		},
	}

	// 1. Positive: valid Ed25519 signature + valid SHA-256 passes.
	got, err := mgr.downloadVerifiedWindowsAsset(context.Background(), baseRel, assetName, 1<<20)
	if err != nil {
		t.Fatalf("expected valid signed asset to pass, got %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("payload mismatch")
	}

	// 2. Negative: invalid Ed25519 signature must be rejected.
	mode = "bad_sig"
	if _, err := mgr.downloadVerifiedWindowsAsset(context.Background(), baseRel, assetName, 1<<20); err == nil || !strings.Contains(err.Error(), "数字签名校验失败") {
		t.Fatalf("expected bad signature rejection, got %v", err)
	}

	// 3. Negative: missing SHA256SUMS.txt.sig when pubkey configured must be rejected.
	mode = "valid"
	noSigRel := ghRelease{
		TagName: "v1.16.0",
		Assets: []testAsset{
			{Name: assetName, BrowserDownloadURL: srv.URL + "/" + assetName, Digest: "sha256:" + hexSum},
			{Name: "SHA256SUMS.txt", BrowserDownloadURL: srv.URL + "/SHA256SUMS.txt"},
		},
	}
	if _, err := mgr.downloadVerifiedWindowsAsset(context.Background(), noSigRel, assetName, 1<<20); err == nil || !strings.Contains(err.Error(), "SHA256SUMS.txt.sig") {
		t.Fatalf("expected missing .sig rejection, got %v", err)
	}

	// 4. Negative: tampered asset bytes must be rejected by SHA-256.
	mode = "tampered_asset"
	if _, err := mgr.downloadVerifiedWindowsAsset(context.Background(), baseRel, assetName, 1<<20); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("expected tampered asset SHA-256 rejection, got %v", err)
	}

	// 5. Negative: GitHub API digest disagreeing with signed SHA256SUMS.txt must be rejected.
	mode = "valid"
	mismatchRel := ghRelease{
		TagName: "v1.16.0",
		Assets: []testAsset{
			{Name: assetName, BrowserDownloadURL: srv.URL + "/" + assetName, Digest: "sha256:" + strings.Repeat("0", 64)},
			{Name: "SHA256SUMS.txt", BrowserDownloadURL: srv.URL + "/SHA256SUMS.txt"},
			{Name: "SHA256SUMS.txt.sig", BrowserDownloadURL: srv.URL + "/SHA256SUMS.txt.sig"},
		},
	}
	if _, err := mgr.downloadVerifiedWindowsAsset(context.Background(), mismatchRel, assetName, 1<<20); err == nil || !strings.Contains(err.Error(), "不一致") {
		t.Fatalf("expected digest mismatch rejection, got %v", err)
	}
}

func TestApplyPortableStagedDirSuccessAndRollback(t *testing.T) {
	installDir := t.TempDir()
	stageDir := t.TempDir()

	// Seed existing files in installDir.
	if err := os.WriteFile(filepath.Join(installDir, "hs-prx.exe"), []byte("old-cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(installDir, "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(installDir, "rules", "geoip-cn.srs"), []byte("old-rule"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Stage updated files.
	if err := os.WriteFile(filepath.Join(stageDir, "hs-prx.exe"), []byte("new-cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(stageDir, "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stageDir, "rules", "geoip-cn.srs"), []byte("new-rule"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stageDir, "install-meta.json"), []byte(`{"install_kind":"portable"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := ApplyPortableStagedDir(stageDir, installDir); err != nil {
		t.Fatalf("ApplyPortableStagedDir failed: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(installDir, "hs-prx.exe")); string(b) != "new-cli" {
		t.Fatalf("hs-prx.exe not replaced: %q", string(b))
	}
	if b, _ := os.ReadFile(filepath.Join(installDir, "rules", "geoip-cn.srs")); string(b) != "new-rule" {
		t.Fatalf("rule not replaced: %q", string(b))
	}
	if b, _ := os.ReadFile(filepath.Join(installDir, "install-meta.json")); !strings.Contains(string(b), "portable") {
		t.Fatalf("new file not installed: %q", string(b))
	}

	// Rollback test: put a directory where a staged file wants to overwrite so replacement fails mid-way.
	if runtime.GOOS != "windows" {
		stage2 := t.TempDir()
		_ = os.WriteFile(filepath.Join(stage2, "a-first.exe"), []byte("v3-first"), 0o755)
		_ = os.WriteFile(filepath.Join(stage2, "z-conflict.exe"), []byte("v3-conflict"), 0o755)
		_ = os.WriteFile(filepath.Join(installDir, "a-first.exe"), []byte("v2-first"), 0o755)
		if err := os.Mkdir(filepath.Join(installDir, "z-conflict.exe"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := ApplyPortableStagedDir(stage2, installDir); err == nil {
			t.Fatalf("expected failure when target path is a directory")
		}
		if b, _ := os.ReadFile(filepath.Join(installDir, "a-first.exe")); string(b) != "v2-first" {
			t.Fatalf("rollback failed: a-first.exe = %q, want v2-first", string(b))
		}
	}
}

func TestSilentInnoSetupArgsHardened(t *testing.T) {
	args := SilentInnoSetupArgs(`C:\logs\inno.log`)
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"/VERYSILENT",
		"/SUPPRESSMSGBOXES",
		"/SP-",
		"/NORESTART",
		"/RESTARTEXITCODE=3010",
		"/NORESTARTAPPLICATIONS",
		"/NOFORCECLOSEAPPLICATIONS",
		`/LOG=C:\logs\inno.log`,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("SilentInnoSetupArgs missing %q: %v", want, args)
		}
	}
}

func TestWindowsPortableAllowlistContainsCoreAndRules(t *testing.T) {
	al := WindowsPortableAllowlist()
	for _, want := range []string{
		"hs-prx.exe",
		"hs-prx-desktop.exe",
		"hs-prx-core.exe",
		"webview2loader.dll",
		"install-meta.json",
		"rules/geoip-cn.srs",
		"rules/geosite-cn.srs",
		"rules/geosite-geolocation-!cn.srs",
	} {
		if !al[want] {
			t.Errorf("WindowsPortableAllowlist missing %q", want)
		}
	}
}

package singbox

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/6667084/HS-PRX/internal/config"
)

func writeFakeSingbox(t *testing.T, path, ver string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\necho \"sing-box version %s\"\n", ver)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.14.6", "1.14.6", 0},
		{"v1.14.6", "1.14.6", 0},
		{"1.14.10", "1.14.6", 1},
		{"1.14.6", "1.15.0", -1},
		{"2.0.0", "1.99.99", 1},
		{"1.14.6-rc.1", "1.14.6", -1},
		{"1.14.6", "1.14.6-beta.2", 1},
		{"1.14.6-beta.2", "1.14.6-beta.10", -1},
		{"1.14.6+build1", "1.14.6+build2", 0},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestResolveBinaryPriorityAndVersionComparison(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX #!/bin/sh stub sing-box binaries; Windows core selection is tested in tun_selection_test.go")
	}
	root := t.TempDir()
	bundledDir := filepath.Join(root, "bundled")
	binDir := filepath.Join(root, "data", "bin")
	customPath := filepath.Join(root, "custom", "sing-box")
	t.Setenv("HS_PRX_BUNDLED_DIR", bundledDir)

	paths := config.Paths{
		ConfigDir:  filepath.Join(root, "cfg"),
		DataDir:    filepath.Join(root, "data"),
		BinDir:     binDir,
		RulesDir:   filepath.Join(root, "data", "rules"),
		RuntimeDir: filepath.Join(root, "data", "runtime"),
	}
	mgr := NewManager(paths)
	ctx := context.Background()

	// 1. Only bundled exists -> picks bundled.
	bundledBin := filepath.Join(bundledDir, CoreBinaryName)
	writeFakeSingbox(t, bundledBin, "1.14.6")
	info, err := mgr.ResolveBinaryInfo(ctx, "")
	if err != nil {
		t.Fatalf("ResolveBinaryInfo (bundled only): %v", err)
	}
	if info.Source != SourceBundled || info.Path != bundledBin || info.Version != "1.14.6" {
		t.Fatalf("unexpected bundled info: %+v", info)
	}

	// 2. Managed updated binary is newer (1.15.0 > 1.14.6) -> picks managed.
	managedBin := filepath.Join(binDir, CoreBinaryName)
	writeFakeSingbox(t, managedBin, "1.15.0")
	info, err = mgr.ResolveBinaryInfo(ctx, "")
	if err != nil {
		t.Fatalf("ResolveBinaryInfo (managed newer): %v", err)
	}
	if info.Source != SourceManaged || info.Path != managedBin || info.Version != "1.15.0" {
		t.Fatalf("expected newer managed binary, got %+v", info)
	}

	// 3. Installer upgrade ships newer bundled (1.16.0 > 1.15.0) -> picks bundled.
	writeFakeSingbox(t, bundledBin, "1.16.0")
	info, err = mgr.ResolveBinaryInfo(ctx, "")
	if err != nil {
		t.Fatalf("ResolveBinaryInfo (bundled newer): %v", err)
	}
	if info.Source != SourceBundled || info.Path != bundledBin || info.Version != "1.16.0" {
		t.Fatalf("expected newer bundled binary after app upgrade, got %+v", info)
	}

	// 4. Managed binary corrupted (exits non-zero) -> falls back to working bundled binary.
	if err := os.WriteFile(managedBin, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	info, err = mgr.ResolveBinaryInfo(ctx, "")
	if err != nil {
		t.Fatalf("ResolveBinaryInfo (managed broken): %v", err)
	}
	if info.Source != SourceBundled || info.Path != bundledBin {
		t.Fatalf("expected fallback to bundled when managed fails, got %+v", info)
	}

	// 5. Explicit user override always wins.
	writeFakeSingbox(t, customPath, "1.13.0")
	info, err = mgr.ResolveBinaryInfo(ctx, customPath)
	if err != nil {
		t.Fatalf("ResolveBinaryInfo (custom override): %v", err)
	}
	if info.Source != SourceCustom || info.Path != customPath {
		t.Fatalf("expected custom override, got %+v", info)
	}
}

func TestSeedBundledRulesPreservesExistingAndHealsCorrupted(t *testing.T) {
	root := t.TempDir()
	bundledDir := filepath.Join(root, "bundled")
	bundledRules := filepath.Join(bundledDir, "rules")
	if err := os.MkdirAll(bundledRules, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HS_PRX_BUNDLED_DIR", bundledDir)

	for _, name := range BundledRuleFilenames {
		payload := []byte("SRS-bundled-" + name + "-0123456789")
		if err := os.WriteFile(filepath.Join(bundledRules, name), payload, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	targetRules := filepath.Join(root, "user-rules")
	if err := os.MkdirAll(targetRules, 0o700); err != nil {
		t.Fatal(err)
	}
	// Pre-populate one valid updated rule (must be preserved) and one corrupted rule (must be healed).
	customCN := []byte("SRS-newer-updated-geosite-cn-99999999")
	if err := os.WriteFile(filepath.Join(targetRules, "geosite-cn.srs"), customCN, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(targetRules, "geoip-cn.srs"), []byte("bad"), 0o644); err != nil {
		t.Fatal(err)
	}

	seeded, err := SeedBundledRules(targetRules)
	if err != nil {
		t.Fatalf("SeedBundledRules: %v", err)
	}
	wantSeeded := len(BundledRuleFilenames) - 1 // all bundled rules except preserved geosite-cn.srs (healed geoip-cn counts)
	if len(seeded) != wantSeeded {
		t.Fatalf("expected %d seeded rules (all missing + healed geoip), got %d: %v", wantSeeded, len(seeded), seeded)
	}
	gotCN, _ := os.ReadFile(filepath.Join(targetRules, "geosite-cn.srs"))
	if !bytes.Equal(gotCN, customCN) {
		t.Fatalf("existing valid rule was overwritten: got %q", gotCN)
	}
	gotGeoIP, _ := os.ReadFile(filepath.Join(targetRules, "geoip-cn.srs"))
	if !bytes.HasPrefix(gotGeoIP, []byte("SRS-bundled-geoip-cn.srs")) {
		t.Fatalf("corrupted rule was not healed: got %q", gotGeoIP)
	}
	gotPvt, _ := os.ReadFile(filepath.Join(targetRules, "geosite-private.srs"))
	if !bytes.HasPrefix(gotPvt, []byte("SRS-bundled-geosite-private.srs")) {
		t.Fatalf("missing rule was not seeded: got %q", gotPvt)
	}
}

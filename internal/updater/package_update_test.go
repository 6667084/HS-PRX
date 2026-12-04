package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/singbox"
)

func withInstallKindHooks(t *testing.T) {
	t.Helper()
	oldGOOS, oldEnv, oldExe, oldLook, oldRun := installKindGOOS, installKindGetenv, installKindExecutable, installKindLookPath, installKindRun
	t.Cleanup(func() {
		installKindGOOS, installKindGetenv, installKindExecutable, installKindLookPath, installKindRun = oldGOOS, oldEnv, oldExe, oldLook, oldRun
	})
}

func TestDetectInstallKind(t *testing.T) {
	withInstallKindHooks(t)
	var queried []string
	deployEnv := ""
	set := func(goos, container, exe string, dpkgOwns, rpmOwns, haveDpkg, haveRPM bool) {
		queried = nil
		installKindGOOS = goos
		installKindGetenv = func(k string) string {
			switch k {
			case "HS_PRX_CONTAINER":
				return container
			case "HS_PRX_DEPLOY_ENV":
				return deployEnv
			}
			return ""
		}
		installKindExecutable = func() (string, error) { return exe, nil }
		installKindLookPath = func(name string) (string, error) {
			if (name == "dpkg-query" && haveDpkg) || (name == "rpm" && haveRPM) {
				return "/usr/bin/" + name, nil
			}
			return "", errors.New("not found")
		}
		installKindRun = func(name string, args ...string) error {
			queried = append(queried, name+" "+strings.Join(args, " "))
			if (name == "dpkg-query" && dpkgOwns) || (name == "rpm" && rpmOwns) {
				return nil
			}
			return errors.New("not owned")
		}
	}

	cases := []struct {
		name                                 string
		goos, container, exe                 string
		dpkgOwns, rpmOwns, haveDpkg, haveRPM bool
		want                                 InstallKind
	}{
		{"container env wins", "linux", "1", "/usr/bin/hs-prx", true, false, true, false, InstallContainer},
		{"container env true", "linux", "true", "/app/hs-prx", false, false, false, false, InstallContainer},
		{"macOS app", "darwin", "", "/Applications/HS-PRX.app/Contents/MacOS/hs-prx", false, false, false, false, InstallSelf},
		{"script install", "linux", "", "/usr/local/bin/hs-prx", true, true, true, true, InstallSelf},
		{"deb", "linux", "", "/usr/bin/hs-prx", true, false, true, true, InstallDeb},
		{"rpm", "linux", "", "/usr/bin/hs-prx", false, true, false, true, InstallRPM},
		{"unowned /usr/bin", "linux", "", "/usr/bin/hs-prx", false, false, true, true, InstallSelf},
		{"container off", "linux", "0", "/usr/bin/hs-prx", true, false, true, false, InstallDeb},
		{"deploy env docker", "linux", "", "/usr/bin/hs-prx", true, false, true, false, InstallContainer},
	}
	for _, tc := range cases {
		deployEnv = ""
		if strings.HasPrefix(tc.name, "deploy env") {
			deployEnv = "docker"
		}
		set(tc.goos, tc.container, tc.exe, tc.dpkgOwns, tc.rpmOwns, tc.haveDpkg, tc.haveRPM)
		if got := detectInstallKind(); got != tc.want {
			t.Errorf("%s: detectInstallKind() = %q, want %q (queries %v)", tc.name, got, tc.want, queried)
		}
	}

	// Only the packaged path is ever queried, and with the exact ownership commands.
	deployEnv = ""
	set("linux", "", "/usr/bin/hs-prx", false, true, true, true)
	_ = detectInstallKind()
	want := []string{"dpkg-query -S /usr/bin/hs-prx", "rpm -qf /usr/bin/hs-prx"}
	if strings.Join(queried, "|") != strings.Join(want, "|") {
		t.Fatalf("unexpected ownership queries %v", queried)
	}
}

func TestStateReportsAppUpdateMode(t *testing.T) {
	root := t.TempDir()
	mgr := NewManager(testUpdaterPaths(root), nil)
	for kind, want := range map[InstallKind][2]string{
		InstallSelf:      {AppUpdateModeSelf, ""},
		InstallDeb:       {AppUpdateModePackage, "sudo hs-prx update app"},
		InstallRPM:       {AppUpdateModePackage, "sudo hs-prx update app"},
		InstallContainer: {AppUpdateModeContainer, "镜像"},
	} {
		mgr.SetInstallKind(kind)
		st := mgr.State()
		if st.AppUpdateMode != want[0] {
			t.Errorf("%s: app_update_mode=%q want %q", kind, st.AppUpdateMode, want[0])
		}
		if want[1] == "" && st.AppUpdateHint != "" || want[1] != "" && !strings.Contains(st.AppUpdateHint, want[1]) {
			t.Errorf("%s: app_update_hint=%q should contain %q", kind, st.AppUpdateHint, want[1])
		}
		raw, _ := json.Marshal(st)
		if !strings.Contains(string(raw), `"app_update_mode":"`+want[0]+`"`) || !strings.Contains(string(raw), `"app_update_hint":`) {
			t.Errorf("%s: JSON field names changed: %s", kind, raw)
		}
	}
}

func testUpdaterPaths(root string) config.Paths {
	return config.Paths{
		ConfigDir:  filepath.Join(root, "cfg"),
		ConfigFile: filepath.Join(root, "cfg", "config.json"),
		DataDir:    filepath.Join(root, "data"),
		BinDir:     filepath.Join(root, "data", "bin"),
		RulesDir:   filepath.Join(root, "data", "rules"),
		RuntimeDir: filepath.Join(root, "data", "runtime"),
		StateFile:  filepath.Join(root, "data", "updater-state.json"),
	}
}

func TestUpdateAppRefusesPackageAndContainerInstalls(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	root := t.TempDir()
	target := filepath.Join(root, "usr", "bin", "hs-prx")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(testUpdaterPaths(root), nil)
	mgr.SetAppInfo("1.4.0", "headless")
	mgr.SetAppReleaseEndpoint(srv.URL+"/app-release", target)

	for _, kind := range []InstallKind{InstallDeb, InstallRPM, InstallContainer} {
		mgr.SetInstallKind(kind)
		_, err := mgr.UpdateApp(context.Background())
		if !IsAppUpdateUnsupported(err) || err.Error() != kind.UpdateHint() {
			t.Fatalf("%s: expected unsupported error with hint, got %v", kind, err)
		}
		if st := mgr.State(); st.AppError != "" || st.AppUpdating {
			t.Fatalf("%s: a refused in-app upgrade must not be recorded as a failure: %+v", kind, st)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("refused upgrades must not touch the network (hits=%d)", hits.Load())
	}
	if data, _ := os.ReadFile(target); string(data) != "old" {
		t.Fatalf("installed binary modified: %q", data)
	}

	// Checking for updates stays available in every mode.
	mgr.SetInstallKind(InstallContainer)
	if _, err := mgr.CheckAppUpdate(context.Background()); err == nil || hits.Load() == 0 {
		t.Fatalf("CheckAppUpdate should still query the release API in container mode (err=%v hits=%d)", err, hits.Load())
	}
}

func TestSelectPackageAssetNameMatchesPackagingScript(t *testing.T) {
	cases := []struct {
		goarch, mode string
		kind         InstallKind
		want         string
	}{
		{"amd64", PackageHeadless, InstallDeb, "hs-prx_1.11.0_amd64.deb"},
		{"arm64", PackageDesktop, InstallDeb, "hs-prx-desktop_1.11.0_arm64.deb"},
		{"amd64", PackageHeadless, InstallRPM, "hs-prx-1.11.0-1.x86_64.rpm"},
		{"arm64", PackageDesktop, InstallRPM, "hs-prx-desktop-1.11.0-1.aarch64.rpm"},
	}
	for _, tc := range cases {
		got, err := selectPackageAssetName("v1.11.0", tc.goarch, tc.mode, tc.kind)
		if err != nil || got != tc.want {
			t.Errorf("selectPackageAssetName(%s,%s,%s) = %q, %v; want %q", tc.goarch, tc.mode, tc.kind, got, err, tc.want)
		}
	}
	if _, err := selectPackageAssetName("1.11.0", "386", PackageHeadless, InstallDeb); err == nil {
		t.Errorf("unsupported architecture must be rejected")
	}
	if _, err := selectPackageAssetName("1.11.0", "amd64", "sing-box", InstallDeb); err == nil {
		t.Errorf("unknown package names must be rejected")
	}
	// Guard against drift with the names scripts/package-linux.sh produces.
	script, err := os.ReadFile(filepath.Join("..", "..", "scripts", "package-linux.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tpl := range []string{
		`DEB_OUT="$DIST_DIR/${PKG_NAME}_${VERSION}_${GOARCH}.deb"`,
		`RPM_OUT="$DIST_DIR/${PKG_NAME}-${VERSION}-1.${RPM_ARCH}.rpm"`,
		`PKG_NAME="hs-prx-desktop"`,
		`PKG_NAME="hs-prx"`,
	} {
		if !strings.Contains(string(script), tpl) {
			t.Fatalf("scripts/package-linux.sh no longer contains %q; update selectPackageAssetName", tpl)
		}
	}
}

type fakePackageRelease struct {
	srv       *httptest.Server
	assetName string
	payload   []byte
	sums      string // SHA256SUMS.txt content ("" = not published)
	dlHits    atomic.Int32
}

func newFakePackageRelease(t *testing.T, ver, assetName string) *fakePackageRelease {
	t.Helper()
	f := &fakePackageRelease{assetName: assetName, payload: []byte("fake-package-" + assetName)}
	sum := sha256.Sum256(f.payload)
	f.sums = fmt.Sprintf("%s  %s\n%s  other.tar.gz\n", hex.EncodeToString(sum[:]), assetName, strings.Repeat("a", 64))
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app-release":
			assets := []map[string]string{{"name": assetName, "browser_download_url": f.srv.URL + "/dl/" + assetName}}
			if f.sums != "" {
				assets = append(assets, map[string]string{"name": "SHA256SUMS.txt", "browser_download_url": f.srv.URL + "/dl/SHA256SUMS.txt"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v" + ver, "assets": assets})
		case "/dl/" + assetName:
			f.dlHits.Add(1)
			_, _ = w.Write(f.payload)
		case "/dl/SHA256SUMS.txt":
			_, _ = w.Write([]byte(f.sums))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func withPackageHooks(t *testing.T, euid int, run func(ctx context.Context, name string, args ...string) ([]byte, error)) {
	t.Helper()
	oldEUID, oldArch, oldRun := packageGeteuid, packageGOARCH, packageRun
	t.Cleanup(func() { packageGeteuid, packageGOARCH, packageRun = oldEUID, oldArch, oldRun })
	packageGeteuid = func() int { return euid }
	packageGOARCH = "amd64"
	packageRun = run
}

func TestUpdateAppViaPackageDeb(t *testing.T) {
	rel := newFakePackageRelease(t, "1.5.0", "hs-prx_1.5.0_amd64.deb")
	root := t.TempDir()
	paths := testUpdaterPaths(root)

	var calls []string
	var installedPayload []byte
	serviceActive, postinstStopsService := true, false
	withPackageHooks(t, 0, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "systemctl" {
			if serviceActive {
				return nil, nil
			}
			return nil, errors.New("inactive")
		}
		if out, ok := pkgDBAnswer(PackageHeadless, "1.4.0", name, args); ok {
			calls = append(calls, name+" "+args[0])
			return out, nil
		}
		calls = append(calls, name+" "+strings.Join(args, " "))
		switch name {
		case "dpkg":
			if len(args) != 2 || args[0] != "-i" || !strings.HasPrefix(args[1], paths.DataDir+string(os.PathSeparator)) {
				return nil, fmt.Errorf("unexpected dpkg args %v", args)
			}
			installedPayload, _ = os.ReadFile(args[1])
			if postinstStopsService {
				serviceActive = false
				return []byte("Setting up hs-prx (1.5.0) ...\nHS-PRX：迁移失败：磁盘已满\n"), nil
			}
			return []byte("Setting up hs-prx (1.5.0) ..."), nil
		case PackagedExecutable:
			return []byte("hs-prx 1.5.0 (linux/amd64, headless)\n"), nil
		}
		return nil, fmt.Errorf("unexpected command %s", name)
	})

	cfg := config.DefaultConfig()
	mgr := NewManager(paths, func() config.Config { return cfg })
	mgr.SetInstallKind(InstallDeb)
	mgr.SetAppInfo("1.4.0", "headless")
	mgr.SetAppReleaseEndpoint(rel.srv.URL+"/app-release", "")

	res, err := mgr.UpdateAppViaPackage(context.Background())
	if err != nil {
		t.Fatalf("UpdateAppViaPackage: %v", err)
	}
	if !res.Updated || res.Version != "1.5.0" || res.TargetKind != "deb" || !strings.Contains(res.Message, "dpkg") || !strings.Contains(res.Message, "已由安装脚本重启") {
		t.Fatalf("unexpected result %+v", res)
	}
	if string(installedPayload) != string(rel.payload) {
		t.Fatalf("dpkg received %q, want the verified package", installedPayload)
	}
	if len(calls) != 4 || calls[0] != "dpkg-query -S" || calls[1] != "dpkg-query -W" || !strings.HasPrefix(calls[2], "dpkg -i ") || calls[3] != PackagedExecutable+" version" {
		t.Fatalf("unexpected commands %v", calls)
	}
	entries, _ := os.ReadDir(paths.DataDir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".pkg-update-") {
			t.Fatalf("package staging dir left behind: %s", e.Name())
		}
	}
	if st := mgr.State(); st.AppVersion != "1.5.0" || st.AppHasUpdate || st.AppError != "" {
		t.Fatalf("unexpected state after package upgrade: %+v", st)
	}

	// A binary replaced in place by an old in-app upgrade (binary 1.5.0, dpkg still 1.4.0) is
	// repaired by installing the package anyway; CheckAppUpdate agrees and names the package.
	calls = nil
	mgr.SetAppInfo("1.5.0", "headless")
	chk, err := mgr.CheckAppUpdate(context.Background())
	if err != nil || !chk.HasUpdate || chk.AssetName != "hs-prx_1.5.0_amd64.deb" {
		t.Fatalf("check must reflect the package decision, got %+v err=%v", chk, err)
	}
	res, err = mgr.UpdateAppViaPackage(context.Background())
	if err != nil || !res.Updated || rel.dlHits.Load() != 2 {
		t.Fatalf("expected package reinstall when dpkg lags behind the binary, got res=%+v err=%v calls=%v", res, err, calls)
	}

	// The package installed but postinstall left a previously running service stopped: report it.
	postinstStopsService = true
	if _, err := mgr.UpdateAppViaPackage(context.Background()); err == nil || !strings.Contains(err.Error(), "未运行") || !strings.Contains(err.Error(), "磁盘已满") {
		t.Fatalf("expected service-down error with postinstall output, got %v", err)
	}
	postinstStopsService, serviceActive = false, true

	// Package and binary both current: nothing is downloaded or installed.
	calls = nil
	packageRun = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if out, ok := pkgDBAnswer(PackageHeadless, "1.5.0", name, args); ok {
			return out, nil
		}
		return nil, fmt.Errorf("unexpected command %s", name)
	}
	if chk, err := mgr.CheckAppUpdate(context.Background()); err != nil || chk.HasUpdate {
		t.Fatalf("binary and package current: check must report no update, got %+v err=%v", chk, err)
	}
	calls = nil
	res, err = mgr.UpdateAppViaPackage(context.Background())
	if err != nil || res.Updated || len(calls) != 2 || rel.dlHits.Load() != 3 {
		t.Fatalf("expected no-op when current, got res=%+v err=%v calls=%v dl=%d", res, err, calls, rel.dlHits.Load())
	}
}

func TestInstalledPackageVersionParsing(t *testing.T) {
	cases := []struct {
		kind InstallKind
		out  string
		err  error
		want string
	}{
		{InstallDeb, "1.10.2-1", nil, "1.10.2"},
		{InstallDeb, "2:1.11.0-1", nil, "1.11.0"},
		{InstallRPM, "1.10.2", nil, "1.10.2"},
		{InstallDeb, "", errors.New("no packages found matching hs-prx"), ""},
		{InstallSelf, "1.0.0", nil, ""},
	}
	for _, tc := range cases {
		withPackageHooks(t, 0, func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return []byte(tc.out), tc.err
		})
		if got := installedPackageVersion(context.Background(), tc.kind, "hs-prx"); got != tc.want {
			t.Errorf("installedPackageVersion(%s, %q) = %q, want %q", tc.kind, tc.out, got, tc.want)
		}
	}
}

func TestUpdateAppViaPackageRejectsBadOrMissingChecksum(t *testing.T) {
	rel := newFakePackageRelease(t, "1.5.0", "hs-prx_1.5.0_amd64.deb")
	root := t.TempDir()
	installed := false
	withPackageHooks(t, 0, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if out, ok := pkgDBAnswer(PackageHeadless, "1.4.0", name, args); ok {
			return out, nil
		}
		installed = true
		return nil, nil
	})
	mgr := NewManager(testUpdaterPaths(root), nil)
	mgr.SetInstallKind(InstallDeb)
	mgr.SetAppInfo("1.4.0", "headless")
	mgr.SetAppReleaseEndpoint(rel.srv.URL+"/app-release", "")

	rel.sums = strings.Repeat("0", 64) + "  " + rel.assetName + "\n"
	if _, err := mgr.UpdateAppViaPackage(context.Background()); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("expected checksum mismatch, got %v", err)
	}
	rel.sums = ""
	if _, err := mgr.UpdateAppViaPackage(context.Background()); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("expected refusal without published checksum, got %v", err)
	}
	if installed {
		t.Fatalf("package manager must not run for unverified packages")
	}
}

func TestUpdateAppViaPackageRPMDesktopAndPrivileges(t *testing.T) {
	rel := newFakePackageRelease(t, "1.5.0", "hs-prx-desktop-1.5.0-1.x86_64.rpm")
	root := t.TempDir()
	var calls []string
	run := func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if out, ok := pkgDBAnswer(PackageDesktop, "1.4.0", name, args); ok {
			return out, nil
		}
		if name == "systemctl" {
			return nil, errors.New("inactive")
		}
		calls = append(calls, name+" "+strings.Join(args, " "))
		if name == PackagedExecutable {
			return []byte("hs-prx 1.5.0 (linux/amd64, desktop)"), nil
		}
		return nil, nil
	}

	// Non-root: refused before any download.
	withPackageHooks(t, 1000, run)
	mgr := NewManager(testUpdaterPaths(root), nil)
	mgr.SetInstallKind(InstallRPM)
	mgr.SetAppInfo("1.4.0", "desktop")
	mgr.SetAppReleaseEndpoint(rel.srv.URL+"/app-release", "")
	if _, err := mgr.UpdateAppViaPackage(context.Background()); err == nil || !strings.Contains(err.Error(), PackageUpdateCommand) {
		t.Fatalf("expected root requirement with sudo hint, got %v", err)
	}
	if rel.dlHits.Load() != 0 || len(calls) != 0 {
		t.Fatalf("non-root must not download or install anything")
	}

	packageGeteuid = func() int { return 0 }
	res, err := mgr.UpdateAppViaPackage(context.Background())
	if err != nil || !res.Updated || res.TargetKind != "rpm" || !strings.Contains(res.Message, "enable --now") {
		t.Fatalf("rpm upgrade failed: %+v err=%v", res, err)
	}
	if len(calls) == 0 || !strings.HasPrefix(calls[0], "rpm -Uvh ") || !strings.HasSuffix(calls[0], "hs-prx-desktop-1.5.0-1.x86_64.rpm") {
		t.Fatalf("unexpected rpm invocation %v", calls)
	}

	// Self-managed installs never go through the package manager.
	mgr.SetInstallKind(InstallSelf)
	if _, err := mgr.UpdateAppViaPackage(context.Background()); err == nil {
		t.Fatalf("self installs must not use UpdateAppViaPackage")
	}
}

func TestRefreshSiblingAssetsUsesNewCoreName(t *testing.T) {
	for _, stagedName := range []string{singbox.CoreBinaryName, singbox.LegacyCoreBinaryName} {
		t.Run(stagedName, func(t *testing.T) {
			stage := t.TempDir()
			prefix := t.TempDir()
			if err := os.WriteFile(filepath.Join(stage, stagedName), []byte("new-core"), 0o755); err != nil {
				t.Fatal(err)
			}
			libDir := filepath.Join(prefix, "lib", "hs-prx")
			if err := os.MkdirAll(libDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(libDir, singbox.LegacyCoreBinaryName), []byte("old-core"), 0o755); err != nil {
				t.Fatal(err)
			}
			refreshSiblingAssets(stage, prefix)
			if data, err := os.ReadFile(filepath.Join(libDir, singbox.CoreBinaryName)); err != nil || string(data) != "new-core" {
				t.Fatalf("core not refreshed under the new name: %q err=%v", data, err)
			}
			if _, err := os.Stat(filepath.Join(libDir, singbox.LegacyCoreBinaryName)); !os.IsNotExist(err) {
				t.Fatalf("legacy lib/hs-prx/sing-box must be removed after refresh (err=%v)", err)
			}
		})
	}

	// Without an existing lib/hs-prx nothing is created.
	stage, prefix := t.TempDir(), t.TempDir()
	_ = os.WriteFile(filepath.Join(stage, singbox.CoreBinaryName), []byte("x"), 0o755)
	refreshSiblingAssets(stage, prefix)
	if _, err := os.Stat(filepath.Join(prefix, "lib")); !os.IsNotExist(err) {
		t.Fatalf("refresh must not create install directories (err=%v)", err)
	}
}

func TestLocalEndpointProxy(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Endpoints = []config.Endpoint{
		{ID: "off", Protocol: "mixed", Listen: "0.0.0.0", Port: 20001, Enabled: false},
		{ID: "a", Protocol: "mixed", Listen: "0.0.0.0", Port: 20002, Enabled: true,
			Auth: config.AuthConfig{Enabled: true, Username: "user-x", Password: "pass-y"}},
	}
	u, ok := LocalEndpointProxy(cfg)
	if !ok || u.String() != "http://user-x:pass-y@127.0.0.1:20002" {
		t.Fatalf("unexpected proxy %v ok=%v", u, ok)
	}
	cfg.Endpoints = []config.Endpoint{{ID: "s", Protocol: "socks5", Listen: "::", Port: 20003, Enabled: true}}
	if u, ok = LocalEndpointProxy(cfg); !ok || u.String() != "socks5://[::1]:20003" {
		t.Fatalf("unexpected socks proxy %v ok=%v", u, ok)
	}
	cfg.Endpoints = nil
	if _, ok = LocalEndpointProxy(cfg); ok {
		t.Fatalf("no enabled endpoint must yield no proxy")
	}
}

// pkgDBAnswer answers dpkg/rpm database queries for a fake installation of pkg at version ver.
func pkgDBAnswer(pkg, ver, name string, args []string) ([]byte, bool) {
	if len(args) == 0 {
		return nil, false
	}
	switch {
	case name == "dpkg-query" && args[0] == "-S":
		return []byte(pkg + ": " + PackagedExecutable + "\n"), true
	case name == "dpkg-query" && args[0] == "-W":
		return []byte(ver + "-1"), true
	case name == "rpm" && args[0] == "-qf":
		return []byte(pkg + "\n"), true
	case name == "rpm" && args[0] == "-q":
		return []byte(ver), true
	}
	return nil, false
}

func TestOwnerPackageParsing(t *testing.T) {
	cases := []struct {
		kind    InstallKind
		out     string
		err     error
		want    string
		wantErr bool
	}{
		{InstallDeb, "hs-prx: /usr/bin/hs-prx\n", nil, PackageHeadless, false},
		{InstallDeb, "hs-prx-desktop: /usr/bin/hs-prx\n", nil, PackageDesktop, false},
		{InstallDeb, "hs-prx-desktop:arm64: /usr/bin/hs-prx\n", nil, PackageDesktop, false},
		{InstallDeb, "diversion by foo from: /usr/bin/hs-prx\nhs-prx: /usr/bin/hs-prx\n", nil, PackageHeadless, false},
		{InstallRPM, "hs-prx-desktop\n", nil, PackageDesktop, false},
		{InstallRPM, "hs-prx\n", nil, PackageHeadless, false},
		{InstallDeb, "hs-prx, hs-prx-desktop: /usr/bin/hs-prx\n", nil, "", true},
		{InstallDeb, "other-pkg: /usr/bin/hs-prx\n", nil, "", true},
		{InstallRPM, "file /usr/bin/hs-prx is not owned by any package\n", errors.New("exit status 1"), "", true},
		{InstallDeb, "", errors.New("exit status 1"), "", true},
	}
	for _, tc := range cases {
		var gotArgs []string
		withPackageHooks(t, 0, func(ctx context.Context, name string, args ...string) ([]byte, error) {
			gotArgs = append([]string{name}, args...)
			return []byte(tc.out), tc.err
		})
		got, err := ownerPackage(context.Background(), tc.kind)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("ownerPackage(%s, %q) = %q, %v; want %q (err=%v)", tc.kind, tc.out, got, err, tc.want, tc.wantErr)
		}
		wantCmd := "dpkg-query -S /usr/bin/hs-prx"
		if tc.kind == InstallRPM {
			wantCmd = "rpm -qf --qf %{NAME}\n /usr/bin/hs-prx"
		}
		if strings.Join(gotArgs, " ") != wantCmd {
			t.Errorf("unexpected owner query %q", strings.Join(gotArgs, " "))
		}
	}
}

// A desktop installation upgraded over SSH (no DISPLAY, so the binary reports "headless") must
// download hs-prx-desktop, never the conflicting headless package; an unknown owner aborts.
func TestUpdateAppViaPackageUsesOwningPackageNotBuildMode(t *testing.T) {
	rel := newFakePackageRelease(t, "1.5.0", "hs-prx-desktop_1.5.0_amd64.deb")
	root := t.TempDir()
	owner := PackageDesktop
	var installedPkg string
	withPackageHooks(t, 0, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "dpkg-query" && len(args) > 0 && args[0] == "-S" && owner == "" {
			return []byte("dpkg-query: no path found matching pattern /usr/bin/hs-prx"), errors.New("exit status 1")
		}
		if out, ok := pkgDBAnswer(owner, "1.4.0", name, args); ok {
			return out, nil
		}
		switch name {
		case "dpkg":
			installedPkg = filepath.Base(args[len(args)-1])
			return nil, nil
		case PackagedExecutable:
			return []byte("hs-prx 1.5.0 (linux/amd64, desktop)"), nil
		case "systemctl":
			return nil, errors.New("inactive")
		}
		return nil, fmt.Errorf("unexpected command %s", name)
	})
	mgr := NewManager(testUpdaterPaths(root), nil)
	mgr.SetInstallKind(InstallDeb)
	mgr.SetAppInfo("1.4.0", "headless") // what a desktop build reports without a display
	mgr.SetAppReleaseEndpoint(rel.srv.URL+"/app-release", "")

	chk, err := mgr.CheckAppUpdate(context.Background())
	if err != nil || chk.AssetName != "hs-prx-desktop_1.5.0_amd64.deb" {
		t.Fatalf("check must name the desktop package, got %+v err=%v", chk, err)
	}
	res, err := mgr.UpdateAppViaPackage(context.Background())
	if err != nil || !res.Updated || installedPkg != "hs-prx-desktop_1.5.0_amd64.deb" {
		t.Fatalf("expected hs-prx-desktop to be installed, got %q res=%+v err=%v", installedPkg, res, err)
	}

	owner, installedPkg = "", ""
	before := rel.dlHits.Load()
	if _, err := mgr.UpdateAppViaPackage(context.Background()); err == nil || !strings.Contains(err.Error(), "所属的软件包") {
		t.Fatalf("unknown owner must abort the upgrade, got %v", err)
	}
	if installedPkg != "" || rel.dlHits.Load() != before {
		t.Fatalf("nothing may be downloaded or installed when the owner is unknown")
	}
}

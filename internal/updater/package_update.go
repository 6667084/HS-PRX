package updater

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/6667084/HS-PRX/internal/singbox"
)

// AppUpdateUnsupportedError is returned by UpdateApp when the installation must be upgraded from
// outside the running process (deb/rpm package or container image). Error() is the user hint.
type AppUpdateUnsupportedError struct {
	Kind InstallKind
}

func (e *AppUpdateUnsupportedError) Error() string { return e.Kind.UpdateHint() }

// IsAppUpdateUnsupported reports whether err means "upgrade this installation outside the app".
func IsAppUpdateUnsupported(err error) bool {
	var target *AppUpdateUnsupportedError
	return errors.As(err, &target)
}

// Hooks for the package-manager upgrade (tests inject fakes).
var (
	packageGeteuid = os.Geteuid
	packageGOARCH  = runtime.GOARCH
	// packageRun runs a package-manager or verification command and returns its combined output.
	packageRun = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, name, args...).CombinedOutput()
	}
)

// selectPackageAssetName returns the release asset produced by scripts/package-linux.sh:
// deb: <pkg>_<ver>_<goarch>.deb, rpm: <pkg>-<ver>-1.<rpmarch>.rpm, where <pkg> is hs-prx
// (headless) or hs-prx-desktop.
func selectPackageAssetName(ver, goarch, buildMode string, kind InstallKind) (string, error) {
	ver = strings.TrimPrefix(strings.TrimSpace(ver), "v")
	pkg := packageName(buildMode)
	switch kind {
	case InstallDeb:
		if goarch != "amd64" && goarch != "arm64" {
			return "", fmt.Errorf("不支持的 Linux 架构：%s", goarch)
		}
		return fmt.Sprintf("%s_%s_%s.deb", pkg, ver, goarch), nil
	case InstallRPM:
		rpmArch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[goarch]
		if rpmArch == "" {
			return "", fmt.Errorf("不支持的 Linux 架构：%s", goarch)
		}
		return fmt.Sprintf("%s-%s-1.%s.rpm", pkg, ver, rpmArch), nil
	default:
		return "", fmt.Errorf("安装方式 %q 不是系统包", kind)
	}
}

// packageName is the deb/rpm package of a build variant.
func packageName(buildMode string) string {
	if buildMode == "desktop" {
		return "hs-prx-desktop"
	}
	return "hs-prx"
}

// installedPackageVersion asks dpkg / rpm for the installed upstream version of pkg ("" if unknown).
func installedPackageVersion(ctx context.Context, kind InstallKind, pkg string) string {
	qctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var out []byte
	var err error
	switch kind {
	case InstallDeb:
		out, err = packageRun(qctx, "dpkg-query", "-W", "-f=${Version}", pkg)
	case InstallRPM:
		out, err = packageRun(qctx, "rpm", "-q", "--qf", "%{VERSION}", pkg)
	default:
		return ""
	}
	if err != nil {
		return ""
	}
	v := strings.TrimSpace(string(out))
	if i := strings.IndexByte(v, ':'); i >= 0 { // deb epoch
		v = v[i+1:]
	}
	if kind == InstallDeb {
		if i := strings.LastIndexByte(v, '-'); i > 0 { // deb revision (nfpm release "1")
			v = v[:i]
		}
	}
	if v == "" || strings.ContainsAny(v, " \n") {
		return ""
	}
	return v
}

// UpdateAppViaPackage upgrades a deb/rpm installation through the package manager. It runs in the
// root command line (`sudo hs-prx update app`), never inside the hardened service: it downloads
// the matching .deb/.rpm of the latest release (same mirror / proxy chain as every other update),
// verifies it against SHA256SUMS.txt and installs it with dpkg -i / rpm -Uvh. The package's
// postinstall script restarts a running service, so dpkg/rpm, the unit file and the binary always
// agree on the installed version.
func (m *Manager) UpdateAppViaPackage(ctx context.Context) (AppResult, error) {
	m.appOpMu.Lock()
	defer m.appOpMu.Unlock()

	kind := m.InstallKind()
	if !kind.IsPackage() {
		return AppResult{}, fmt.Errorf("当前安装方式（%s）不是系统包，无需通过包管理器升级", kind)
	}
	if packageGeteuid() != 0 {
		return AppResult{}, fmt.Errorf("通过系统包升级需要 root 权限，请执行：%s", PackageUpdateCommand)
	}

	m.mu.Lock()
	m.state.AppUpdating = true
	m.state.AppError = ""
	apiURL := m.appReleaseAPIURL
	curVer := m.appCurrentVersion
	buildMode := m.appBuildMode
	m.mu.Unlock()

	succeeded := false
	defer func() {
		m.mu.Lock()
		m.state.AppUpdating = false
		if succeeded {
			m.state.AppCheckedAt = time.Now()
			m.lastAppFail = time.Time{}
		} else {
			m.lastAppFail = time.Now()
		}
		m.mu.Unlock()
		m.saveState()
	}()
	fail := func(err error) (AppResult, error) {
		m.setAppErr(err)
		return AppResult{}, err
	}

	rel, err := m.fetchLatestRelease(ctx, apiURL)
	if err != nil {
		return fail(err)
	}
	latest := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	m.mu.Lock()
	m.state.AppVersion = curVer
	m.state.AppLatest = latest
	if u := strings.TrimSpace(rel.HTMLURL); u != "" {
		m.state.AppReleaseURL = u
	}
	m.mu.Unlock()

	// The package database is the source of truth: an installation whose binary was replaced in
	// place by an older in-app upgrade still reports the old package version and gets repaired
	// (unit file, directories, file list) by installing the current package.
	installedVer := curVer
	if pkgVer := installedPackageVersion(ctx, kind, packageName(buildMode)); pkgVer != "" {
		if installedVer == "" || singbox.CompareVersions(pkgVer, installedVer) < 0 {
			installedVer = pkgVer
		}
	}
	if installedVer != "" && singbox.CompareVersions(installedVer, latest) >= 0 {
		m.mu.Lock()
		m.state.AppHasUpdate = false
		m.mu.Unlock()
		succeeded = true
		return AppResult{
			Updated:        false,
			CurrentVersion: curVer,
			Version:        curVer,
			TargetKind:     string(kind),
			Message:        fmt.Sprintf("当前已是最新版 HS-PRX v%s", curVer),
		}, nil
	}

	assetName, err := selectPackageAssetName(latest, packageGOARCH, buildMode, kind)
	if err != nil {
		return fail(err)
	}
	pkgBytes, err := m.downloadReleaseAsset(ctx, rel, assetName, 160<<20, true)
	if err != nil {
		return fail(err)
	}

	if err := os.MkdirAll(m.paths.DataDir, 0o700); err != nil {
		return fail(err)
	}
	stage, err := os.MkdirTemp(m.paths.DataDir, ".pkg-update-*")
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(stage)
	pkgPath := filepath.Join(stage, assetName)
	if err := os.WriteFile(pkgPath, pkgBytes, 0o644); err != nil {
		return fail(err)
	}

	installCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	var tool string
	var args []string
	if kind == InstallDeb {
		tool, args = "dpkg", []string{"-i", pkgPath}
	} else {
		tool, args = "rpm", []string{"-Uvh", pkgPath}
	}
	if out, err := packageRun(installCtx, tool, args...); err != nil {
		return fail(fmt.Errorf("%s 安装 %s 失败：%v（%s）", tool, assetName, err, tailText(string(out), 1200)))
	}

	// The package replaced /usr/bin/hs-prx: confirm the installed binary reports the new version.
	if out, err := packageRun(installCtx, PackagedExecutable, "version"); err != nil || !strings.Contains(string(out), latest) {
		return fail(fmt.Errorf("%s 已执行，但 %s version 未报告 v%s（输出：%s）", tool, PackagedExecutable, latest, strings.TrimSpace(string(out))))
	}

	m.mu.Lock()
	m.state.AppVersion = latest
	m.state.AppLatest = latest
	m.state.AppHasUpdate = false
	m.state.AppUpdatedAt = time.Now()
	m.state.AppError = ""
	m.mu.Unlock()
	succeeded = true

	return AppResult{
		Updated:        true,
		CurrentVersion: curVer,
		Version:        latest,
		TargetKind:     string(kind),
		TargetPath:     PackagedExecutable,
		Message: fmt.Sprintf("HS-PRX 已通过 %s 升级至 v%s（%s，SHA-256 校验通过）；hs-prx 服务若在运行，安装脚本已自动重启",
			tool, latest, assetName),
	}, nil
}

func tailText(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return "…" + s[len(s)-max:]
}

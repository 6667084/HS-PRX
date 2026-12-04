package updater

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/6667084/HS-PRX/internal/singbox"
)

type AppCheckResult struct {
	CurrentVersion string `json:"current_version"`
	LatestVersion  string `json:"latest_version"`
	HasUpdate      bool   `json:"has_update"`
	AssetName      string `json:"asset_name,omitempty"`
	ReleaseURL     string `json:"release_url,omitempty"`
}

type AppResult struct {
	Updated        bool   `json:"updated"`
	CurrentVersion string `json:"current_version"`
	Version        string `json:"version"`
	TargetKind     string `json:"target_kind,omitempty"`
	TargetPath     string `json:"target_path,omitempty"`
	ServerPID      int    `json:"server_pid,omitempty"`
	Restarting     bool   `json:"restarting"`
	Message        string `json:"message"`
}

type appInstallTarget struct {
	kind    string // "macos_app" | "binary"
	path    string // e.g. /Applications/HS-PRX.app or /usr/local/bin/hs-prx
	exePath string // executable path inside bundle or direct binary path
}

// SetAppInfo registers the running HS-PRX version and build mode ("desktop" | "headless" | "cli").
func (m *Manager) SetAppInfo(version, buildMode string) {
	v := strings.TrimPrefix(strings.TrimSpace(version), "v")
	m.mu.Lock()
	m.appCurrentVersion = v
	m.appBuildMode = strings.TrimSpace(buildMode)
	m.state.AppVersion = v
	if m.state.AppLatest != "" && v != "" {
		m.state.AppHasUpdate = singbox.CompareVersions(m.state.AppLatest, v) > 0
	} else {
		m.state.AppHasUpdate = false
	}
	m.mu.Unlock()
}

// SetAppUpdateFoundCallback registers an optional notification callback invoked once per newly discovered app version.
func (m *Manager) SetAppUpdateFoundCallback(fn func(latest, releaseURL string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onAppUpdateFound = fn
}

// SetAppReleaseEndpoint overrides the HS-PRX GitHub release API URL and install target (used in unit tests).
func (m *Manager) SetAppReleaseEndpoint(apiURL, targetOverride string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if apiURL != "" {
		m.appReleaseAPIURL = apiURL
	}
	if targetOverride != "" {
		m.appInstallTargetOverride = targetOverride
	}
}

func selectAppAssetName(ver, goos, goarch, buildMode string) (string, error) {
	ver = strings.TrimPrefix(strings.TrimSpace(ver), "v")
	switch goos {
	case "darwin":
		if goarch != "arm64" && goarch != "amd64" {
			return "", fmt.Errorf("不支持的 macOS 架构：%s", goarch)
		}
		return fmt.Sprintf("hs-prx-%s-darwin-%s.tar.gz", ver, goarch), nil
	case "linux":
		if goarch != "arm64" && goarch != "amd64" {
			return "", fmt.Errorf("不支持的 Linux 架构：%s", goarch)
		}
		if buildMode == "desktop" {
			return fmt.Sprintf("hs-prx-%s-linux-%s-desktop.tar.gz", ver, goarch), nil
		}
		return fmt.Sprintf("hs-prx-%s-linux-%s.tar.gz", ver, goarch), nil
	default:
		return "", fmt.Errorf("当前操作系统 %s 暂不支持在线自更新", goos)
	}
}

// CheckAppUpdate queries the latest HS-PRX GitHub Release (routing via active proxy when online)
// without modifying disk or restarting the application.
func (m *Manager) CheckAppUpdate(ctx context.Context) (AppCheckResult, error) {
	m.mu.RLock()
	apiURL := m.appReleaseAPIURL
	curVer := m.appCurrentVersion
	buildMode := m.appBuildMode
	m.mu.RUnlock()

	rel, err := m.fetchLatestRelease(ctx, apiURL)
	if err != nil {
		m.mu.Lock()
		m.state.AppError = err.Error()
		m.lastAppFail = time.Now()
		m.mu.Unlock()
		m.saveState()
		return AppCheckResult{}, err
	}

	latest := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	hasUpdate := curVer != "" && singbox.CompareVersions(latest, curVer) > 0
	var assetName string
	if kind := m.InstallKind(); kind.IsPackage() {
		// Same decision as UpdateAppViaPackage: the owning package and its recorded version count.
		// If the owner cannot be determined, report on the binary version and name no asset.
		if pkg, perr := ownerPackage(ctx, kind); perr == nil {
			installed := effectivePackageVersion(ctx, kind, pkg, curVer)
			hasUpdate = installed != "" && singbox.CompareVersions(latest, installed) > 0
			assetName, _ = selectPackageAssetName(latest, packageGOARCH, pkg, kind)
		}
	} else if kind != InstallPackageUnverified {
		assetName, _ = selectAppAssetName(latest, runtime.GOOS, runtime.GOARCH, buildMode)
	}
	releaseURL := strings.TrimSpace(rel.HTMLURL)
	if releaseURL == "" {
		releaseURL = "https://github.com/6667084/HS-PRX/releases/tag/" + rel.TagName
	}

	var notifyCB func(string, string)
	m.mu.Lock()
	m.state.AppVersion = curVer
	m.state.AppLatest = latest
	m.state.AppHasUpdate = hasUpdate
	m.state.AppReleaseURL = releaseURL
	m.state.AppCheckedAt = time.Now()
	m.state.AppError = ""
	m.lastAppFail = time.Time{}
	if hasUpdate && m.lastNotifiedAppVer != latest && m.onAppUpdateFound != nil {
		m.lastNotifiedAppVer = latest
		notifyCB = m.onAppUpdateFound
	}
	m.mu.Unlock()
	m.saveState()

	if notifyCB != nil {
		go notifyCB(latest, releaseURL)
	}

	return AppCheckResult{
		CurrentVersion: curVer,
		LatestVersion:  latest,
		HasUpdate:      hasUpdate,
		AssetName:      assetName,
		ReleaseURL:     releaseURL,
	}, nil
}

// UpdateApp checks, downloads, SHA-256 verifies, validates, and atomically installs the latest HS-PRX release.
// Caller is responsible for triggering graceful restart when res.Updated is true.
func (m *Manager) UpdateApp(ctx context.Context) (AppResult, error) {
	m.appOpMu.Lock()
	defer m.appOpMu.Unlock()

	// deb/rpm and container installs are never modified in place: the package database (resp. the
	// image) is the single source of truth, and the hardened service cannot write /usr anyway. The
	// same holds while ownership of /usr/bin/hs-prx could not be verified (package-unverified).
	if kind := m.InstallKind(); kind != InstallSelf && kind != "" {
		return AppResult{}, &AppUpdateUnsupportedError{Kind: kind}
	}

	if err := m.paths.Ensure(); err != nil {
		return AppResult{}, err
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

	rel, err := m.fetchLatestRelease(ctx, apiURL)
	if err != nil {
		m.setAppErr(err)
		return AppResult{}, err
	}

	latest := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	releaseURL := strings.TrimSpace(rel.HTMLURL)
	if releaseURL == "" {
		releaseURL = "https://github.com/6667084/HS-PRX/releases/tag/" + rel.TagName
	}

	m.mu.Lock()
	m.state.AppVersion = curVer
	m.state.AppLatest = latest
	m.state.AppReleaseURL = releaseURL
	m.mu.Unlock()

	if curVer != "" && singbox.CompareVersions(curVer, latest) >= 0 {
		m.mu.Lock()
		m.state.AppHasUpdate = false
		m.state.AppError = ""
		m.mu.Unlock()
		succeeded = true
		return AppResult{
			Updated:        false,
			CurrentVersion: curVer,
			Version:        curVer,
			Message:        fmt.Sprintf("当前已是最新版 HS-PRX v%s", curVer),
		}, nil
	}

	assetName, err := selectAppAssetName(latest, runtime.GOOS, runtime.GOARCH, buildMode)
	if err != nil {
		m.setAppErr(err)
		return AppResult{}, err
	}

	archiveBytes, err := m.downloadReleaseAsset(ctx, rel, assetName, 160<<20, false)
	if err != nil {
		m.setAppErr(err)
		return AppResult{}, err
	}

	stageRoot, err := os.MkdirTemp(m.paths.DataDir, ".app-update-*")
	if err != nil {
		m.setAppErr(err)
		return AppResult{}, err
	}
	defer os.RemoveAll(stageRoot)

	if err := extractTarGzSafe(archiveBytes, stageRoot); err != nil {
		err = fmt.Errorf("解压更新包失败：%w", err)
		m.setAppErr(err)
		return AppResult{}, err
	}

	target, err := m.resolveAppInstallTarget()
	if err != nil {
		m.setAppErr(err)
		return AppResult{}, err
	}

	if err := verifyStagedApp(ctx, stageRoot, latest); err != nil {
		m.setAppErr(err)
		return AppResult{}, err
	}

	if err := installStagedApp(stageRoot, target, true); err != nil {
		m.setAppErr(err)
		return AppResult{}, err
	}

	m.mu.Lock()
	m.state.AppVersion = latest
	m.state.AppLatest = latest
	m.state.AppHasUpdate = false
	m.state.AppUpdatedAt = time.Now()
	m.state.AppError = ""
	m.mu.Unlock()
	succeeded = true
	m.saveState()

	return AppResult{
		Updated:        true,
		CurrentVersion: curVer,
		Version:        latest,
		TargetKind:     target.kind,
		TargetPath:     target.path,
		Message:        fmt.Sprintf("HS-PRX 已升级至 v%s（SHA-256 校验通过）", latest),
	}, nil
}

// downloadReleaseAsset downloads a release asset through the configured GitHub mirror / proxy
// fallback chain and verifies it against the asset digest or SHA256SUMS.txt. requireDigest refuses
// assets without any published checksum (always the case for packages installed as root).
func (m *Manager) downloadReleaseAsset(ctx context.Context, rel ghRelease, assetName string, maxBytes int64, requireDigest bool) ([]byte, error) {
	var officialURL, expectedDigest, sumsURL string
	for _, a := range rel.Assets {
		switch a.Name {
		case assetName:
			officialURL = a.BrowserDownloadURL
			expectedDigest = strings.TrimSpace(a.Digest)
		case "SHA256SUMS.txt":
			sumsURL = a.BrowserDownloadURL
		}
	}
	if officialURL == "" {
		return nil, fmt.Errorf("发布版本 %s 缺少当前平台安装包 %s", rel.TagName, assetName)
	}

	wantSHA256, err := m.resolveExpectedSHA256(ctx, assetName, expectedDigest, sumsURL)
	if err != nil {
		return nil, err
	}
	if requireDigest && wantSHA256 == "" {
		return nil, fmt.Errorf("发布版本 %s 未提供 %s 的 SHA-256 校验信息，出于安全原因拒绝安装", rel.TagName, assetName)
	}

	mirrorPrefix := ""
	if m.getConfig != nil {
		mirrorPrefix = strings.TrimSpace(m.getConfig().Updates.GitHubMirror)
	}
	if mirrorPrefix != "" && wantSHA256 == "" {
		return nil, errors.New("官方未提供 SHA-256 校验摘要，出于安全原因拒绝通过镜像下载应用更新包")
	}
	mirrorURL := applyMirrorPrefix(officialURL, mirrorPrefix)

	latest := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	data, err := m.downloadWithFallback(ctx, officialURL, mirrorURL, maxBytes)
	if err != nil {
		return nil, fmt.Errorf("下载 HS-PRX v%s 更新包失败：%w", latest, err)
	}

	if wantSHA256 != "" {
		sum := sha256.Sum256(data)
		got := hex.EncodeToString(sum[:])
		if !strings.EqualFold(got, wantSHA256) {
			return nil, fmt.Errorf("HS-PRX 更新包 SHA-256 校验不匹配（实得 %s，期望 %s）", got, wantSHA256)
		}
	}
	return data, nil
}

func (m *Manager) resolveExpectedSHA256(ctx context.Context, assetName, digestField, sumsURL string) (string, error) {
	if strings.HasPrefix(digestField, "sha256:") {
		h := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(digestField, "sha256:")))
		if len(h) == 64 {
			return h, nil
		}
	}
	if sumsURL == "" {
		return "", nil
	}
	data, err := m.downloadWithFallback(ctx, sumsURL, m.applyMirror(sumsURL), 1<<20)
	if err != nil {
		return "", fmt.Errorf("下载 SHA256SUMS.txt 校验清单失败：%w", err)
	}
	h := parseSHA256Sums(data, assetName)
	if h == "" {
		return "", fmt.Errorf("SHA256SUMS.txt 中未找到 %s 的校验记录", assetName)
	}
	return h, nil
}

func parseSHA256Sums(data []byte, assetName string) string {
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		if name == assetName && len(fields[0]) == 64 {
			return strings.ToLower(fields[0])
		}
	}
	return ""
}

func extractTarGzSafe(archiveBytes []byte, destDir string) error {
	gz, err := gzip.NewReader(bytes.NewReader(archiveBytes))
	if err != nil {
		return err
	}
	defer gz.Close()

	const maxTotal int64 = 256 << 20
	const maxFile int64 = 160 << 20
	var totalWritten int64

	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}

	tr := tar.NewReader(io.LimitReader(gz, maxTotal))
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}

		cleanName := filepath.Clean(hdr.Name)
		if cleanName == "." || cleanName == "" {
			continue
		}
		if filepath.IsAbs(cleanName) || strings.HasPrefix(cleanName, ".."+string(os.PathSeparator)) || cleanName == ".." {
			return fmt.Errorf("更新包包含非法路径：%s", hdr.Name)
		}

		targetPath := filepath.Join(absDest, cleanName)
		rel, err := filepath.Rel(absDest, targetPath)
		if err != nil || strings.HasPrefix(rel, "..") {
			return fmt.Errorf("更新包路径越界：%s", hdr.Name)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(targetPath, os.FileMode(hdr.Mode)&0o755|0o700); err != nil {
				return err
			}
		case tar.TypeReg:
			if hdr.Size > maxFile {
				return fmt.Errorf("更新包内单文件过大：%s", hdr.Name)
			}
			if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode)&0o755)
			if err != nil {
				return err
			}
			n, copyErr := io.Copy(f, io.LimitReader(tr, maxFile+1))
			closeErr := f.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
			if n > maxFile {
				return fmt.Errorf("更新包内文件超出大小上限：%s", hdr.Name)
			}
			totalWritten += n
			if totalWritten > maxTotal {
				return errors.New("更新包解压总大小超出限制")
			}
		case tar.TypeSymlink:
			linkTarget := hdr.Linkname
			if filepath.IsAbs(linkTarget) {
				return fmt.Errorf("更新包包含非法绝对符号链接：%s -> %s", hdr.Name, linkTarget)
			}
			resolved := filepath.Clean(filepath.Join(filepath.Dir(targetPath), linkTarget))
			relLink, err := filepath.Rel(absDest, resolved)
			if err != nil || strings.HasPrefix(relLink, "..") {
				return fmt.Errorf("更新包符号链接越界：%s -> %s", hdr.Name, linkTarget)
			}
			if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
				return err
			}
			_ = os.Remove(targetPath)
			if err := os.Symlink(linkTarget, targetPath); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Manager) resolveAppInstallTarget() (appInstallTarget, error) {
	m.mu.RLock()
	override := strings.TrimSpace(m.appInstallTargetOverride)
	m.mu.RUnlock()

	if override != "" {
		if runtime.GOOS == "darwin" && strings.HasSuffix(strings.ToLower(override), ".app") {
			return appInstallTarget{
				kind:    "macos_app",
				path:    override,
				exePath: filepath.Join(override, "Contents", "MacOS", "hs-prx"),
			}, nil
		}
		return appInstallTarget{
			kind:    "binary",
			path:    override,
			exePath: override,
		}, nil
	}

	exe, err := os.Executable()
	if err != nil {
		return appInstallTarget{}, fmt.Errorf("无法定位当前程序路径：%w", err)
	}
	if realExe, err := filepath.EvalSymlinks(exe); err == nil && realExe != "" {
		exe = realExe
	}

	if runtime.GOOS == "darwin" {
		const marker = ".app/Contents/MacOS/"
		if idx := strings.Index(exe, marker); idx > 0 {
			appBundle := exe[:idx+4] // includes ".app"
			return appInstallTarget{
				kind:    "macos_app",
				path:    appBundle,
				exePath: filepath.Join(appBundle, "Contents", "MacOS", "hs-prx"),
			}, nil
		}
	}

	return appInstallTarget{
		kind:    "binary",
		path:    exe,
		exePath: exe,
	}, nil
}

func verifyStagedApp(ctx context.Context, stageRoot, expectedVer string) error {
	var binPath string
	if runtime.GOOS == "darwin" {
		appPath := filepath.Join(stageRoot, "HS-PRX.app")
		binPath = filepath.Join(appPath, "Contents", "MacOS", "hs-prx")
		if _, err := os.Stat(binPath); err != nil {
			return errors.New("更新包缺少 HS-PRX.app/Contents/MacOS/hs-prx")
		}
		if xattrPath, err := exec.LookPath("xattr"); err == nil {
			_ = exec.Command(xattrPath, "-dr", "com.apple.quarantine", appPath).Run()
		}
	} else {
		binPath = filepath.Join(stageRoot, "hs-prx")
		if _, err := os.Stat(binPath); err != nil {
			return errors.New("更新包缺少 hs-prx 主程序")
		}
	}
	_ = os.Chmod(binPath, 0o755)

	vCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(vCtx, binPath, "version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("新版本程序预校验失败：%v（%s）", err, strings.TrimSpace(string(out)))
	}
	text := strings.TrimSpace(string(out))
	if expectedVer != "" && !strings.Contains(text, expectedVer) {
		return fmt.Errorf("新版本程序版本号不匹配：输出 %q，期望包含 %q", text, expectedVer)
	}
	return nil
}

// installStagedApp installs an extracted release. refreshSiblings also refreshes the bundled core
// and rule-sets next to a Linux binary install (…/lib/hs-prx, …/share/hs-prx); it is only ever
// true for self-managed installs, never for deb/rpm or container installations.
func installStagedApp(stageRoot string, target appInstallTarget, refreshSiblings bool) error {
	if runtime.GOOS == "darwin" && target.kind == "macos_app" {
		srcApp := filepath.Join(stageRoot, "HS-PRX.app")
		return installMacOSAppBundle(srcApp, target.path)
	}

	var srcBin string
	if runtime.GOOS == "darwin" {
		srcBin = filepath.Join(stageRoot, "HS-PRX.app", "Contents", "MacOS", "hs-prx")
	} else {
		srcBin = filepath.Join(stageRoot, "hs-prx")
	}
	if err := installBinaryAtomic(srcBin, target.path); err != nil {
		return err
	}

	// On Linux, also refresh sibling bundled core & .srs rules if the install directory is writable.
	if runtime.GOOS == "linux" && refreshSiblings {
		refreshSiblingAssets(stageRoot, filepath.Dir(filepath.Dir(target.path)))
	}
	return nil
}

// refreshSiblingAssets copies the core (hs-prx-core; release archives from before 1.11 call it
// sing-box) and the .srs rule-sets from an extracted release into <prefix>/lib/hs-prx and
// <prefix>/share/hs-prx/rules — only when those directories already exist. The core is always
// written under the new name and a legacy lib/hs-prx/sing-box is removed afterwards.
func refreshSiblingAssets(stageRoot, prefixDir string) {
	stagedCore := filepath.Join(stageRoot, singbox.CoreBinaryName)
	if _, err := os.Stat(stagedCore); err != nil {
		stagedCore = filepath.Join(stageRoot, singbox.LegacyCoreBinaryName)
	}
	if _, err := os.Stat(stagedCore); err == nil {
		libDir := filepath.Join(prefixDir, "lib", "hs-prx")
		if _, statErr := os.Stat(libDir); statErr == nil {
			if installBinaryAtomicNoElevate(stagedCore, filepath.Join(libDir, singbox.CoreBinaryName)) == nil {
				_ = os.Remove(filepath.Join(libDir, singbox.LegacyCoreBinaryName))
			}
		}
	}
	stagedRulesDir := filepath.Join(stageRoot, "rules")
	if entries, err := os.ReadDir(stagedRulesDir); err == nil {
		rulesDestDir := filepath.Join(prefixDir, "share", "hs-prx", "rules")
		if _, statErr := os.Stat(rulesDestDir); statErr == nil {
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".srs") {
					continue
				}
				if b, rerr := os.ReadFile(filepath.Join(stagedRulesDir, e.Name())); rerr == nil {
					_ = writeAtomicBytes(filepath.Join(rulesDestDir, e.Name()), b, 0o644)
				}
			}
		}
	}
}

func installMacOSAppBundle(srcApp, destApp string) error {
	parent := filepath.Dir(destApp)
	base := filepath.Base(destApp)
	ts := time.Now().UnixNano()
	stagedNext := filepath.Join(parent, fmt.Sprintf(".%s.new.%d", base, ts))
	backupOld := filepath.Join(parent, fmt.Sprintf(".%s.old.%d", base, ts))

	// Attempt direct non-privileged atomic swap first (succeeds when /Applications/HS-PRX.app is user-writable).
	directErr := func() error {
		if err := moveOrCopyDir(srcApp, stagedNext); err != nil {
			return err
		}
		hadExisting := false
		if _, err := os.Stat(destApp); err == nil {
			hadExisting = true
			if err := os.Rename(destApp, backupOld); err != nil {
				_ = os.RemoveAll(stagedNext)
				return err
			}
		}
		if err := os.Rename(stagedNext, destApp); err != nil {
			if hadExisting {
				_ = os.Rename(backupOld, destApp)
			}
			_ = os.RemoveAll(stagedNext)
			return err
		}
		if hadExisting {
			_ = os.RemoveAll(backupOld)
		}
		return nil
	}()

	if directErr != nil {
		if !isPermissionErr(directErr) {
			return fmt.Errorf("替换 %s 失败：%w", destApp, directErr)
		}
		// Automatically request macOS administrator authorization via native Touch ID / password sheet.
		if err := runMacOSPrivilegedSwap(srcApp, destApp, stagedNext, backupOld); err != nil {
			return err
		}
	}

	if xattrPath, err := exec.LookPath("xattr"); err == nil {
		_ = exec.Command(xattrPath, "-dr", "com.apple.quarantine", destApp).Run()
	}
	lsreg := "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
	if _, err := os.Stat(lsreg); err == nil {
		_ = exec.Command(lsreg, "-f", destApp).Run()
	}
	return nil
}

func runMacOSPrivilegedSwap(srcApp, destApp, stagedNext, backupOld string) error {
	shellCmd := fmt.Sprintf(
		"set -e; rm -rf %s %s; /bin/cp -Rp %s %s; if [ -d %s ]; then /bin/mv %s %s; fi; if ! /bin/mv %s %s; then if [ -d %s ]; then /bin/mv %s %s; fi; rm -rf %s; exit 1; fi; rm -rf %s; /usr/bin/xattr -dr com.apple.quarantine %s 2>/dev/null || true",
		shellQuote(stagedNext), shellQuote(backupOld),
		shellQuote(srcApp), shellQuote(stagedNext),
		shellQuote(destApp), shellQuote(destApp), shellQuote(backupOld),
		shellQuote(stagedNext), shellQuote(destApp),
		shellQuote(backupOld), shellQuote(backupOld), shellQuote(destApp),
		shellQuote(stagedNext), shellQuote(backupOld),
		shellQuote(destApp),
	)
	script := `on run argv
do shell script (item 1 of argv) with prompt "HS-PRX 需要管理员权限以更新应用程序目录中的最新版本。" with administrator privileges
end run`
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "osascript", "-e", script, shellCmd).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		low := strings.ToLower(msg)
		if strings.Contains(low, "-128") || strings.Contains(low, "user canceled") || strings.Contains(msg, "已取消") {
			return errors.New("已取消管理员授权，本次应用升级未执行")
		}
		if msg != "" {
			return fmt.Errorf("管理员授权更新失败：%s", msg)
		}
		return fmt.Errorf("管理员授权更新失败：%w", err)
	}
	return nil
}

func installBinaryAtomic(srcBin, destBin string) error {
	err := installBinaryAtomicNoElevate(srcBin, destBin)
	if err == nil {
		return nil
	}
	if !isPermissionErr(err) {
		return fmt.Errorf("替换程序 %s 失败：%w", destBin, err)
	}
	if runtime.GOOS == "linux" && (os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "") {
		if pkexecPath, lookErr := exec.LookPath("pkexec"); lookErr == nil {
			tmpNext := fmt.Sprintf("%s.new.%d", destBin, time.Now().UnixNano())
			cmdStr := fmt.Sprintf("set -e; install -m 0755 %s %s && mv -f %s %s",
				shellQuote(srcBin), shellQuote(tmpNext), shellQuote(tmpNext), shellQuote(destBin))
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			out, perr := exec.CommandContext(ctx, pkexecPath, "/bin/sh", "-c", cmdStr).CombinedOutput()
			if perr == nil {
				return nil
			}
			msg := strings.TrimSpace(string(out))
			if strings.Contains(strings.ToLower(msg), "dismissed") || strings.Contains(strings.ToLower(msg), "cancel") {
				return errors.New("已取消管理员授权，本次应用升级未执行")
			}
			return fmt.Errorf("管理员授权更新失败：%s", msg)
		}
	}
	if errors.Is(err, syscall.EROFS) {
		return fmt.Errorf("%s 所在文件系统为只读（服务运行在 systemd 安全沙箱中），请在服务器终端执行：%s", destBin, PackageUpdateCommand)
	}
	return fmt.Errorf("当前用户无权写入 %s，请使用 %s 完成升级", destBin, PackageUpdateCommand)
}

func installBinaryAtomicNoElevate(srcBin, destBin string) error {
	data, err := os.ReadFile(srcBin)
	if err != nil {
		return err
	}
	if err := writeAtomicBytes(destBin, data, 0o755); err != nil {
		return err
	}
	syncDir(filepath.Dir(destBin))
	return nil
}

func moveOrCopyDir(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// Cross-filesystem fallback (EXDEV): preserve permissions and symlinks via copy.
	return copyDirRecursive(src, dst)
}

func copyDirRecursive(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		}
		if info.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
}

func isPermissionErr(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EROFS)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (m *Manager) setAppErr(err error) {
	m.mu.Lock()
	m.state.AppError = err.Error()
	m.mu.Unlock()
}

// RestartExitCode is returned by background daemon processes managed by systemd or macOS launchd
// (where KeepAlive has SuccessfulExit=false) so the OS service manager reliably relaunches the updated binary.
const RestartExitCode = 75

const relaunchMarkerFilename = "relaunch.pending"

type relaunchMarker struct {
	OldPID    int       `json:"old_pid"`
	Version   string    `json:"version,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// ResolveCurrentAppTarget resolves the current executable or macOS .app bundle path.
// Desktop processes should call this early at startup and cache the result so an in-place
// bundle swap never causes a late os.Executable() lookup to point to a moved/deleted ".old" path.
func ResolveCurrentAppTarget() (targetKind, targetPath string) {
	exe, err := os.Executable()
	if err != nil || strings.TrimSpace(exe) == "" {
		return "", ""
	}
	if realExe, err := filepath.EvalSymlinks(exe); err == nil && realExe != "" {
		exe = realExe
	}
	if runtime.GOOS == "darwin" {
		const marker = ".app/Contents/MacOS/"
		if idx := strings.Index(exe, marker); idx > 0 {
			return "macos_app", exe[:idx+4]
		}
	}
	return "binary", exe
}

// WriteRelaunchMarker records a short-lived marker in runtimeDir so the freshly relaunched
// desktop instance knows an in-place upgrade restart is underway and patiently waits for
// locks/daemon transitions instead of exiting on a transient race.
func WriteRelaunchMarker(runtimeDir string, oldPID int, version string) error {
	if strings.TrimSpace(runtimeDir) == "" {
		return nil
	}
	if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
		return err
	}
	payload, err := json.Marshal(relaunchMarker{
		OldPID:    oldPID,
		Version:   strings.TrimSpace(version),
		CreatedAt: time.Now(),
	})
	if err != nil {
		return err
	}
	return writeAtomicBytes(filepath.Join(runtimeDir, relaunchMarkerFilename), append(payload, '\n'), 0o600)
}

// HasRecentRelaunchMarker reports whether a relaunch marker written within maxAge exists in runtimeDir.
func HasRecentRelaunchMarker(runtimeDir string, maxAge time.Duration) bool {
	if strings.TrimSpace(runtimeDir) == "" {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(runtimeDir, relaunchMarkerFilename))
	if err != nil {
		return false
	}
	var mk relaunchMarker
	if err := json.Unmarshal(raw, &mk); err != nil {
		return false
	}
	if mk.CreatedAt.IsZero() {
		return false
	}
	if maxAge <= 0 {
		maxAge = 45 * time.Second
	}
	age := time.Since(mk.CreatedAt)
	return age >= -5*time.Second && age <= maxAge
}

// ClearRelaunchMarker removes the transient upgrade relaunch marker.
func ClearRelaunchMarker(runtimeDir string) {
	if strings.TrimSpace(runtimeDir) == "" {
		return
	}
	_ = os.Remove(filepath.Join(runtimeDir, relaunchMarkerFilename))
}

var darwinLaunchDaemonPIDChecker = defaultDarwinLaunchDaemonPIDChecker

func defaultDarwinLaunchDaemonPIDChecker(pid int) bool {
	if runtime.GOOS != "darwin" || pid <= 1 {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "launchctl", "print", "system/io.hsprx.daemon").CombinedOutput()
	if err != nil {
		return false
	}
	return matchLaunchctlPrintPID(string(out), pid)
}

func matchLaunchctlPrintPID(out string, pid int) bool {
	if pid <= 0 {
		return false
	}
	needle := "pid = " + strconv.Itoa(pid)
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == needle {
			return true
		}
	}
	return false
}

// IsManagedByServiceManager reports whether the current background service process is supervised by
// Linux systemd or macOS LaunchDaemon and should delegate restart to the OS service manager.
func IsManagedByServiceManager() bool {
	if os.Getenv("INVOCATION_ID") != "" {
		return true
	}
	if svc := strings.TrimSpace(os.Getenv("XPC_SERVICE_NAME")); svc != "" && strings.Contains(svc, "io.hsprx.daemon") {
		return true
	}
	// On macOS, some LaunchDaemon configurations report XPC_SERVICE_NAME="0" or omit it.
	// When parent PID is launchd (1), verify directly whether system/io.hsprx.daemon owns our PID.
	if runtime.GOOS == "darwin" && os.Getppid() == 1 && darwinLaunchDaemonPIDChecker != nil {
		if darwinLaunchDaemonPIDChecker(os.Getpid()) {
			return true
		}
	}
	return false
}

// RelaunchOptions controls how the detached post-upgrade relaunch helper waits and verifies startup.
type RelaunchOptions struct {
	TargetKind   string
	TargetPath   string
	OrigArgs     []string
	DataDir      string
	RuntimeDir   string
	WaitPID      int // defaults to os.Getpid()
	ExtraWaitPID int // optional background daemon PID to wait briefly for in attached desktop mode
}

// SpawnRelaunchHelper spawns a detached shell helper that waits for the current PID to exit cleanly
// and then launches the upgraded HS-PRX app or binary.
func SpawnRelaunchHelper(targetKind, targetPath string, origArgs []string) error {
	return SpawnRelaunchHelperWithOptions(RelaunchOptions{
		TargetKind: targetKind,
		TargetPath: targetPath,
		OrigArgs:   origArgs,
	})
}

func buildMacOSAppRelaunchScript(opts RelaunchOptions) string {
	pid := opts.WaitPID
	if pid <= 0 {
		pid = os.Getpid()
	}
	quotedApp := shellQuote(opts.TargetPath)
	binPath := filepath.Join(opts.TargetPath, "Contents", "MacOS", "hs-prx")
	quotedBin := shellQuote(binPath)
	lsreg := "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"

	logTarget := "/dev/null"
	if strings.TrimSpace(opts.DataDir) != "" {
		logTarget = shellQuote(filepath.Join(opts.DataDir, "relaunch.log"))
	}

	lockFile := ""
	if strings.TrimSpace(opts.RuntimeDir) != "" {
		lockFile = filepath.Join(opts.RuntimeDir, "hs-prx-desktop.lock")
	}

	var b strings.Builder
	fmt.Fprintf(&b, "LOG=%s\n", logTarget)
	b.WriteString("log() { [ \"$LOG\" != \"/dev/null\" ] && printf '[%s] %s\\n' \"$(date '+%H:%M:%S')\" \"$*\" >> \"$LOG\" 2>/dev/null || true; }\n")
	if logTarget != "/dev/null" {
		b.WriteString(": > \"$LOG\" 2>/dev/null || true\n")
	}
	fmt.Fprintf(&b, "OLD_PID=%d\n", pid)
	fmt.Fprintf(&b, "EXTRA_PID=%d\n", opts.ExtraWaitPID)
	fmt.Fprintf(&b, "APP=%s\n", quotedApp)
	fmt.Fprintf(&b, "BIN=%s\n", quotedBin)
	fmt.Fprintf(&b, "LSREG=%s\n", shellQuote(lsreg))
	fmt.Fprintf(&b, "LOCK_FILE=%s\n", shellQuote(lockFile))

	b.WriteString(`log "relaunch helper started old_pid=$OLD_PID extra_pid=$EXTRA_PID app=$APP"
i=0
while kill -0 "$OLD_PID" 2>/dev/null && [ "$i" -lt 150 ]; do
  sleep 0.2
  i=$((i + 1))
done
if kill -0 "$OLD_PID" 2>/dev/null; then
  log "old_pid=$OLD_PID still alive after 30s, sending TERM"
  kill -TERM "$OLD_PID" 2>/dev/null || true
  j=0
  while kill -0 "$OLD_PID" 2>/dev/null && [ "$j" -lt 15 ]; do
    sleep 0.2
    j=$((j + 1))
  done
fi
log "old_pid exited wait_ticks=$i"
if [ "$EXTRA_PID" -gt 1 ] && [ "$EXTRA_PID" -ne "$OLD_PID" ]; then
  k=0
  while kill -0 "$EXTRA_PID" 2>/dev/null && [ "$k" -lt 30 ]; do
    sleep 0.2
    k=$((k + 1))
  done
  log "extra_pid wait_ticks=$k"
fi
sleep 0.35
if [ -x /usr/bin/xattr ]; then
  /usr/bin/xattr -dr com.apple.quarantine "$APP" >/dev/null 2>&1 || true
fi
if [ -x "$LSREG" ]; then
  "$LSREG" -f "$APP" >/dev/null 2>&1 || true
fi

is_new_alive() {
  if [ -n "$LOCK_FILE" ]; then
    if [ -f "$LOCK_FILE" ]; then
      npid="$(tr -dc '0-9' < "$LOCK_FILE" 2>/dev/null || true)"
      if [ -n "$npid" ] && [ "$npid" -gt 1 ] && [ "$npid" != "$OLD_PID" ] && [ "$npid" != "$EXTRA_PID" ] && kill -0 "$npid" 2>/dev/null; then
        return 0
      fi
    fi
    return 1
  fi
  for p in $(pgrep -f "$BIN" 2>/dev/null || true); do
    if [ -n "$p" ] && [ "$p" != "$OLD_PID" ] && [ "$p" != "$EXTRA_PID" ] && [ "$p" != "$$" ] && kill -0 "$p" 2>/dev/null; then
      cmdline="$(ps -p "$p" -o command= 2>/dev/null || true)"
      case "$cmdline" in
        *" serve"*) ;;
        *) return 0 ;;
      esac
    fi
  done
  return 1
}

wait_new_alive() {
  w=0
  while [ "$w" -lt 14 ]; do
    if is_new_alive; then
      # Confirm the new process stays alive briefly and didn't exit immediately on startup race.
      sleep 0.4
      if is_new_alive; then
        return 0
      fi
    fi
    sleep 0.25
    w=$((w + 1))
  done
  return 1
}

launched=0
for attempt in 1 2 3; do
  if [ "$attempt" -eq 2 ]; then
    log "attempt 2: /usr/bin/open -a $APP"
    /usr/bin/open -a "$APP" >> "$LOG" 2>&1 || true
  else
    if [ "$attempt" -eq 3 ] && [ -x "$LSREG" ]; then
      "$LSREG" -f "$APP" >/dev/null 2>&1 || true
    fi
    log "attempt $attempt: /usr/bin/open -n $APP"
    /usr/bin/open -n "$APP" >> "$LOG" 2>&1 || true
  fi
  if wait_new_alive; then
    launched=1
    log "relaunch verified alive on attempt $attempt"
    break
  fi
  log "attempt $attempt did not produce live instance yet"
  sleep 0.6
done

if [ "$launched" -eq 0 ] && [ -x "$BIN" ]; then
  log "falling back to direct binary launch: $BIN"
  env -u XPC_SERVICE_NAME -u LAUNCH_JOB_LABEL nohup "$BIN" >/dev/null 2>&1 </dev/null &
  if wait_new_alive; then
    launched=1
    log "fallback binary launch verified alive"
  else
    log "fallback binary launch failed to verify"
  fi
fi
`)
	return b.String()
}

// SpawnRelaunchHelperWithOptions spawns a detached shell helper that waits for the current PID
// to exit cleanly, launches the upgraded HS-PRX app or binary, and verifies that the new instance
// actually starts (falling back to direct binary launch if macOS LaunchServices fails silently).
// For headless/background `serve` processes running under systemd or macOS LaunchDaemon, no helper
// is spawned because the process exits with RestartExitCode (non-zero) so launchd/systemd restarts it.
// For macOS desktop GUI `.app` processes (even when originally launched by a user LaunchAgent), we
// always spawn the detached relaunch helper and exit cleanly with code 0 so the upgraded GUI opens
// immediately without LaunchAgent spawning a duplicate instance.
func SpawnRelaunchHelperWithOptions(opts RelaunchOptions) error {
	isServeProcess := len(opts.OrigArgs) > 0 && opts.OrigArgs[0] == "serve"
	if os.Getenv("INVOCATION_ID") != "" {
		return nil
	}
	if isServeProcess && IsManagedByServiceManager() {
		return nil
	}

	pid := opts.WaitPID
	if pid <= 0 {
		pid = os.Getpid()
		opts.WaitPID = pid
	}

	var script string
	if runtime.GOOS == "darwin" && opts.TargetKind == "macos_app" && !isServeProcess {
		script = buildMacOSAppRelaunchScript(opts)
	} else {
		execBin := opts.TargetPath
		if runtime.GOOS == "darwin" && opts.TargetKind == "macos_app" {
			execBin = filepath.Join(opts.TargetPath, "Contents", "MacOS", "hs-prx")
		}
		parts := make([]string, 0, 1+len(opts.OrigArgs))
		parts = append(parts, shellQuote(execBin))
		for _, a := range opts.OrigArgs {
			parts = append(parts, shellQuote(a))
		}
		launchCmd := "env -u XPC_SERVICE_NAME -u LAUNCH_JOB_LABEL " + strings.Join(parts, " ")
		script = fmt.Sprintf(
			"i=0; while kill -0 %d 2>/dev/null && [ $i -lt 150 ]; do sleep 0.2; i=$((i+1)); done; sleep 0.4; nohup %s >/dev/null 2>&1 </dev/null &",
			pid, launchCmd,
		)
	}

	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

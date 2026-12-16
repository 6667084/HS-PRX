package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/6667084/HS-PRX/internal/fileutil"
)

// WindowsPortableAllowlist returns the exact set of lowercase slash-separated relative paths
// permitted inside a Windows portable or headless release .zip archive.
func WindowsPortableAllowlist() map[string]bool {
	m := map[string]bool{
		"hs-prx.exe":              true,
		"hs-prx-desktop.exe":      true,
		"hs-prx-core.exe":         true,
		"webview2loader.dll":      true,
		"install-meta.json":       true,
		"third_party_notices.txt": true,
	}
	for _, rs := range DefaultRuleSources {
		if name := strings.TrimSpace(rs.Filename); name != "" {
			m["rules/"+strings.ToLower(name)] = true
		}
	}
	return m
}

// SilentInnoSetupArgs returns the hardened, non-destructive silent installer flags for Inno Setup 6.
// Notice /NOFORCECLOSEAPPLICATIONS and /NORESTARTAPPLICATIONS ensure Inno never abruptly kills active
// proxy connections (our coordinator performs graceful shutdown & relaunch).
func SilentInnoSetupArgs(logPath string) []string {
	args := []string{
		"/VERYSILENT",
		"/SUPPRESSMSGBOXES",
		"/SP-",
		"/NORESTART",
		"/RESTARTEXITCODE=3010",
		"/NORESTARTAPPLICATIONS",
		"/NOFORCECLOSEAPPLICATIONS",
	}
	if strings.TrimSpace(logPath) != "" {
		args = append(args, "/LOG="+logPath)
	}
	return args
}

// downloadVerifiedWindowsAsset downloads a Windows release asset (.exe installer or .zip) and enforces:
//  1. SHA256SUMS.txt must exist and pass strict parsing (no malformed hashes or case-colliding duplicate names).
//  2. When ReleaseSigningPublicKeysCSV (or requireSig) is configured, SHA256SUMS.txt.sig MUST exist and
//     pass Ed25519 signature verification over the raw SHA256SUMS.txt bytes.
//  3. If GitHub API reports an asset digest, it must agree with SHA256SUMS.txt.
//  4. Downloaded bytes SHA-256 must exactly match the signed manifest digest.
func (m *Manager) downloadVerifiedWindowsAsset(ctx context.Context, rel ghRelease, assetName string, maxBytes int64) ([]byte, error) {
	var officialURL, apiDigest, sumsURL, sigURL string
	for _, a := range rel.Assets {
		switch a.Name {
		case assetName:
			officialURL = a.BrowserDownloadURL
			apiDigest = strings.TrimSpace(a.Digest)
		case "SHA256SUMS.txt":
			sumsURL = a.BrowserDownloadURL
		case "SHA256SUMS.txt.sig":
			sigURL = a.BrowserDownloadURL
		}
	}
	if officialURL == "" {
		return nil, fmt.Errorf("发布版本 %s 缺少 Windows 更新包 %s", rel.TagName, assetName)
	}
	if sumsURL == "" {
		return nil, fmt.Errorf("发布版本 %s 缺少 SHA256SUMS.txt 校验清单，出于安全原因拒绝安装", rel.TagName)
	}

	sumsRaw, err := m.downloadWithFallback(ctx, sumsURL, m.applyMirror(sumsURL), 1<<20)
	if err != nil {
		return nil, fmt.Errorf("下载 SHA256SUMS.txt 失败：%w", err)
	}

	pubKeys, err := TrustedReleasePublicKeys()
	if err != nil {
		return nil, fmt.Errorf("解析内置发布签名公钥失败：%w", err)
	}
	requireSig := len(pubKeys) > 0 || strings.TrimSpace(os.Getenv("HS_PRX_REQUIRE_RELEASE_SIG")) == "1"
	if requireSig {
		if len(pubKeys) == 0 {
			return nil, errors.New("已强制要求 Ed25519 发布签名验证，但未配置任何可信发布公钥")
		}
		if sigURL == "" {
			return nil, fmt.Errorf("发布版本 %s 缺少 SHA256SUMS.txt.sig 数字签名，拒绝安装", rel.TagName)
		}
		sigRaw, serr := m.downloadWithFallback(ctx, sigURL, m.applyMirror(sigURL), 64<<10)
		if serr != nil {
			return nil, fmt.Errorf("下载 SHA256SUMS.txt.sig 失败：%w", serr)
		}
		if verr := VerifyManifestSignature(sumsRaw, sigRaw, pubKeys); verr != nil {
			return nil, verr
		}
	}

	checksums, err := ParseChecksumsStrict(sumsRaw)
	if err != nil {
		return nil, err
	}
	wantSHA, ok := checksums[assetName]
	if !ok || len(wantSHA) != 64 {
		return nil, fmt.Errorf("SHA256SUMS.txt 中缺少 %s 的校验条目", assetName)
	}

	if strings.HasPrefix(apiDigest, "sha256:") {
		ghSHA := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(apiDigest, "sha256:")))
		if len(ghSHA) == 64 && ghSHA != wantSHA {
			return nil, fmt.Errorf("GitHub 资产摘要与 SHA256SUMS.txt 不一致（%s），拒绝安装", assetName)
		}
	}

	mirrorPrefix := ""
	if m.getConfig != nil {
		mirrorPrefix = strings.TrimSpace(m.getConfig().Updates.GitHubMirror)
	}
	mirrorURL := applyMirrorPrefix(officialURL, mirrorPrefix)
	data, err := m.downloadWithFallback(ctx, officialURL, mirrorURL, maxBytes)
	if err != nil {
		return nil, fmt.Errorf("下载 Windows 更新包 %s 失败：%w", assetName, err)
	}

	sum := sha256.Sum256(data)
	got := hex.EncodeToString(sum[:])
	if !strings.EqualFold(got, wantSHA) {
		return nil, fmt.Errorf("Windows 更新包 %s SHA-256 校验失败（实得 %s，期望 %s）", assetName, got, wantSHA)
	}
	return data, nil
}

// ApplyPortableStagedDir replaces files in installDir with the validated payload files in stagePayloadDir.
// Every replaced file is backed up first; if any replacement fails, all previously replaced files are
// rolled back to their original state so portable installations are never left half-upgraded.
func ApplyPortableStagedDir(stagePayloadDir, installDir string) error {
	absStage, err := filepath.Abs(stagePayloadDir)
	if err != nil {
		return err
	}
	absInstall, err := filepath.Abs(installDir)
	if err != nil {
		return err
	}

	type stagedItem struct {
		rel      string
		srcPath  string
		dstPath  string
		bakPath  string
		existed  bool
		replaced bool
	}
	var items []stagedItem
	err = filepath.WalkDir(absStage, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(absStage, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(absInstall, rel)
		if !strings.HasPrefix(dst, absInstall+string(filepath.Separator)) {
			return fmt.Errorf("目标路径越界：%q", rel)
		}
		items = append(items, stagedItem{
			rel:     rel,
			srcPath: path,
			dstPath: dst,
			bakPath: fmt.Sprintf("%s.hsprx-bak-%d", dst, time.Now().UnixNano()),
		})
		return nil
	})
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return errors.New("暂存目录为空，无可替换文件")
	}

	rollback := func() error {
		var rbErrs []string
		for i := len(items) - 1; i >= 0; i-- {
			it := items[i]
			if !it.replaced {
				// File was not replaced yet; clean up any created backup if present.
				if it.existed {
					_ = os.Remove(it.bakPath)
				}
				continue
			}
			if it.existed {
				data, rerr := os.ReadFile(it.bakPath)
				if rerr != nil {
					rbErrs = append(rbErrs, fmt.Sprintf("读取备份 %s 失败：%v（备份保留在 %s）", it.rel, rerr, it.bakPath))
					continue
				}
				if werr := fileutil.WriteFileAtomic(it.dstPath, data, 0o755); werr != nil {
					rbErrs = append(rbErrs, fmt.Sprintf("恢复 %s 失败：%v（备份保留在 %s）", it.rel, werr, it.bakPath))
					continue
				}
				_ = os.Remove(it.bakPath)
			} else {
				if rerr := os.Remove(it.dstPath); rerr != nil && !os.IsNotExist(rerr) {
					rbErrs = append(rbErrs, fmt.Sprintf("清理新建文件 %s 失败：%v", it.rel, rerr))
				}
			}
		}
		if len(rbErrs) > 0 {
			return fmt.Errorf("回滚部分失败：%s", strings.Join(rbErrs, "；"))
		}
		return nil
	}

	for i := range items {
		it := &items[i]
		if err := os.MkdirAll(filepath.Dir(it.dstPath), 0o755); err != nil {
			if rbErr := rollback(); rbErr != nil {
				return fmt.Errorf("创建目标目录失败（%s）：%w；%v", it.rel, err, rbErr)
			}
			return fmt.Errorf("创建目标目录失败（%s）：%w", it.rel, err)
		}
		if prev, rerr := os.ReadFile(it.dstPath); rerr == nil {
			it.existed = true
			if werr := os.WriteFile(it.bakPath, prev, 0o600); werr != nil {
				if rbErr := rollback(); rbErr != nil {
					return fmt.Errorf("备份旧文件失败（%s）：%w；%v", it.rel, werr, rbErr)
				}
				return fmt.Errorf("备份旧文件失败（%s）：%w", it.rel, werr)
			}
		}
		newBytes, err := os.ReadFile(it.srcPath)
		if err != nil {
			if rbErr := rollback(); rbErr != nil {
				return fmt.Errorf("读取新文件失败（%s）：%w；%v", it.rel, err, rbErr)
			}
			return fmt.Errorf("读取新文件失败（%s）：%w", it.rel, err)
		}
		mode := os.FileMode(0o644)
		low := strings.ToLower(it.rel)
		if strings.HasSuffix(low, ".exe") || strings.HasSuffix(low, ".dll") {
			mode = 0o755
		}
		if err := fileutil.WriteFileAtomic(it.dstPath, newBytes, mode); err != nil {
			if rbErr := rollback(); rbErr != nil {
				return fmt.Errorf("写入新文件失败（%s）：%w；%v", it.rel, err, rbErr)
			}
			return fmt.Errorf("写入新文件失败（%s）：%w", it.rel, err)
		}
		it.replaced = true
	}

	for _, it := range items {
		if it.existed {
			_ = os.Remove(it.bakPath)
		}
	}
	return nil
}

// CleanupOldWindowsStaging removes staging subdirectories older than maxAge so completed external
// coordinators don't leave files behind under <DataDir>/staging.
func CleanupOldWindowsStaging(dataDir string, maxAge time.Duration) {
	if strings.TrimSpace(dataDir) == "" {
		return
	}
	if maxAge <= 0 {
		maxAge = 10 * time.Minute
	}
	stagingDir := filepath.Join(dataDir, "staging")
	entries, err := os.ReadDir(stagingDir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "app-update-") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.RemoveAll(filepath.Join(stagingDir, e.Name()))
		}
	}
}

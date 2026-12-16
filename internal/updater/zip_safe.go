package updater

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

var winReservedDeviceNames = map[string]struct{}{
	"CON": {}, "PRN": {}, "AUX": {}, "NUL": {},
	"COM1": {}, "COM2": {}, "COM3": {}, "COM4": {}, "COM5": {}, "COM6": {}, "COM7": {}, "COM8": {}, "COM9": {},
	"LPT1": {}, "LPT2": {}, "LPT3": {}, "LPT4": {}, "LPT5": {}, "LPT6": {}, "LPT7": {}, "LPT8": {}, "LPT9": {},
}

// ValidateSafeZipPath rejects any archive entry path that could escape destDir or trigger
// Windows NTFS path edge cases (traversal, drive/UNC prefixes, ADS ':', reserved device names,
// trailing dot/space, control chars, or empty segments).
func ValidateSafeZipPath(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("空的归档条目路径")
	}
	if strings.ContainsRune(raw, '\x00') {
		return "", fmt.Errorf("非法归档路径（含空字节）：%q", raw)
	}
	for _, r := range raw {
		if r < 0x20 {
			return "", fmt.Errorf("非法归档路径（含控制字符）：%q", raw)
		}
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, `\`) {
		return "", fmt.Errorf("拒绝绝对或 UNC 归档路径：%q", raw)
	}
	if len(raw) >= 2 && raw[1] == ':' {
		return "", fmt.Errorf("拒绝带盘符的归档路径：%q", raw)
	}
	if strings.ContainsRune(raw, ':') {
		return "", fmt.Errorf("拒绝含冒号/ADS 的归档路径：%q", raw)
	}
	norm := strings.ReplaceAll(raw, `\`, "/")
	norm = strings.TrimSuffix(norm, "/")
	if norm == "" || norm == "." {
		return "", errors.New("空的规范化归档路径")
	}
	parts := strings.Split(norm, "/")
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("拒绝路径遍历或空路径段：%q", raw)
		}
		if strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, ".") {
			return "", fmt.Errorf("拒绝含尾部空格或点号的文件名（Windows NTFS 风险）：%q", raw)
		}
		base := seg
		if dot := strings.IndexByte(base, '.'); dot >= 0 {
			base = base[:dot]
		}
		if _, reserved := winReservedDeviceNames[strings.ToUpper(base)]; reserved {
			return "", fmt.Errorf("拒绝 Windows 保留设备名：%q", raw)
		}
	}
	cleaned := path.Clean(norm)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("非法规范化归档路径：%q", raw)
	}
	return cleaned, nil
}

// ExtractSingboxFromZip safely extracts the single upstream sing-box[.exe] regular file
// from a Windows sing-box release .zip archive with strict bomb & path-safety checks.
func ExtractSingboxFromZip(archiveBytes []byte) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(archiveBytes), int64(len(archiveBytes)))
	if err != nil {
		return nil, fmt.Errorf("打开 sing-box zip 归档失败：%w", err)
	}
	const (
		maxEntries = 128
		maxBinSize = 180 << 20
	)
	if len(zr.File) > maxEntries {
		return nil, fmt.Errorf("归档条目数过多（%d > %d）", len(zr.File), maxEntries)
	}
	seenLower := make(map[string]struct{}, len(zr.File))
	var found []byte
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("拒绝归档中的符号链接条目：%q", f.Name)
		}
		clean, err := ValidateSafeZipPath(f.Name)
		if err != nil {
			return nil, err
		}
		key := strings.ToLower(clean)
		if _, dup := seenLower[key]; dup {
			return nil, fmt.Errorf("归档包含大小写碰撞重名条目：%q", f.Name)
		}
		seenLower[key] = struct{}{}

		base := strings.ToLower(path.Base(clean))
		if base != "sing-box.exe" && base != "sing-box" {
			continue
		}
		if found != nil {
			return nil, errors.New("归档包含多个 sing-box 可执行文件，已拒绝")
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("读取归档内核条目失败：%w", err)
		}
		data, rerr := readAllStrict(rc, maxBinSize)
		_ = rc.Close()
		if rerr != nil {
			return nil, rerr
		}
		found = data
	}
	if len(found) == 0 {
		return nil, errors.New("归档中未找到 sing-box 可执行文件")
	}
	return found, nil
}

// ExtractAllowlistedZip extracts ONLY regular files matching allowlist (keyed by lowercase
// normalized slash path relative to archive root or optional single top-level directory) into destDir.
// Any unexpected file, symlink, path traversal, case-collision, or size-limit overflow aborts cleanly.
func ExtractAllowlistedZip(archiveBytes []byte, allowlist map[string]bool, destDir string) (map[string]string, error) {
	zr, err := zip.NewReader(bytes.NewReader(archiveBytes), int64(len(archiveBytes)))
	if err != nil {
		return nil, fmt.Errorf("打开更新压缩包失败：%w", err)
	}
	const (
		maxEntries = 128
		maxFile    = 180 << 20
		maxTotal   = 320 << 20
	)
	if len(zr.File) > maxEntries {
		return nil, fmt.Errorf("更新包条目过多（%d）", len(zr.File))
	}

	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(absDest, 0o700); err != nil {
		return nil, err
	}

	seenLower := make(map[string]struct{}, len(zr.File))
	extracted := make(map[string]string)
	var totalBytes int64

	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("更新包包含禁止的符号链接：%q", f.Name)
		}
		clean, err := ValidateSafeZipPath(f.Name)
		if err != nil {
			return nil, err
		}
		// Match either direct path or single top-level wrapper folder (e.g. hs-prx-1.16.0/...).
		rel := clean
		if !allowlist[strings.ToLower(rel)] {
			if idx := strings.IndexByte(clean, '/'); idx > 0 {
				candidate := clean[idx+1:]
				if allowlist[strings.ToLower(candidate)] {
					rel = candidate
				}
			}
		}
		relLower := strings.ToLower(rel)
		if !allowlist[relLower] {
			return nil, fmt.Errorf("更新包包含未列入白名单的文件：%q", f.Name)
		}
		if _, dup := seenLower[relLower]; dup {
			return nil, fmt.Errorf("更新包包含大小写碰撞重复文件：%q", f.Name)
		}
		seenLower[relLower] = struct{}{}

		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, rerr := readAllStrict(rc, maxFile)
		_ = rc.Close()
		if rerr != nil {
			return nil, fmt.Errorf("读取更新包条目 %s 失败：%w", rel, rerr)
		}
		totalBytes += int64(len(data))
		if totalBytes > maxTotal {
			return nil, errors.New("更新包解压总体积超出安全上限")
		}

		dstPath := filepath.Join(absDest, filepath.FromSlash(rel))
		if !strings.HasPrefix(dstPath, absDest+string(filepath.Separator)) {
			return nil, fmt.Errorf("拒绝越界目标路径：%q", rel)
		}
		if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(dstPath, data, 0o600); err != nil {
			return nil, err
		}
		extracted[relLower] = dstPath
	}

	if len(extracted) == 0 {
		return nil, errors.New("更新包内未找到任何有效白名单文件")
	}
	return extracted, nil
}

// copyStreamStrict is a small helper to prevent unused io import issues in future zip helpers.
var _ = io.EOF

//go:build !windows

package singbox

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Pre-1.11 installs named the core "sing-box" (bundled next to the app or in …/lib/hs-prx, and the
// managed copy in BinDir). An in-place upgrade from such a version leaves only those files behind.
// adoptLegacyCores moves them to the new name before anything executes them, so the core never
// runs under its old name:
//   - BinDir/sing-box is renamed to BinDir/hs-prx-core (BinDir belongs to HS-PRX);
//   - a bundled legacy core is renamed in place when its directory is dedicated to HS-PRX and
//     writable, otherwise it is copied to BinDir/hs-prx-core and used as the managed core.
//
// Everything is best effort: on any error the legacy file is simply ignored.
func (m *Manager) adoptLegacyCores(ctx context.Context) {
	binDir := m.paths.BinDir
	if binDir != "" {
		adoptLegacyManaged(binDir)
	}
	if FindBundledBinary() != "" {
		return
	}
	legacy, renameOK := findLegacyBundledBinary()
	if legacy == "" {
		return
	}
	if renameOK {
		target := filepath.Join(filepath.Dir(legacy), CoreBinaryName)
		if _, err := os.Lstat(target); os.IsNotExist(err) {
			if err := os.Rename(legacy, target); err == nil {
				return
			}
		}
	}
	if binDir != "" {
		copyLegacyIntoBinDir(ctx, legacy, binDir)
	}
}

// adoptLegacyManaged renames BinDir/sing-box to BinDir/hs-prx-core. If both exist the more
// recently written file wins (a downgrade to <1.11 followed by an upgrade writes sing-box again).
// A symlink (allowed by older versions, which followed links) is renamed as a link, so relative
// targets inside BinDir keep resolving.
func adoptLegacyManaged(binDir string) {
	legacy := filepath.Join(binDir, LegacyCoreBinaryName)
	if !isExecutableFile(legacy) { // follows symlinks, like the pre-1.11 lookup
		return
	}
	li, err := os.Stat(legacy)
	if err != nil {
		return
	}
	target := filepath.Join(binDir, CoreBinaryName)
	if ti, err := os.Stat(target); err == nil && !li.ModTime().After(ti.ModTime()) {
		_ = os.Remove(legacy)
		return
	}
	_ = os.Rename(legacy, target)
}

// copyLegacyIntoBinDir copies a read-only legacy bundled core to BinDir/hs-prx-core (keeping its
// mtime, so the copy is recognised as already adopted on the next start). An existing managed core
// is only replaced when the legacy one reports a strictly newer version.
func copyLegacyIntoBinDir(ctx context.Context, legacy, binDir string) {
	li, err := os.Stat(legacy)
	if err != nil {
		return
	}
	target := filepath.Join(binDir, CoreBinaryName)
	ti, targetErr := os.Stat(target)
	if targetErr == nil && !li.ModTime().After(ti.ModTime()) {
		return
	}
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		return
	}
	tmp, err := os.CreateTemp(binDir, ".core-adopt-*")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tmpName)
		}
	}()
	src, err := os.Open(legacy)
	if err != nil {
		_ = tmp.Close()
		return
	}
	_, copyErr := io.Copy(tmp, src)
	_ = src.Close()
	if copyErr != nil || tmp.Chmod(0o755) != nil || tmp.Sync() != nil {
		_ = tmp.Close()
		return
	}
	if tmp.Close() != nil {
		return
	}
	if targetErr == nil {
		newVer, newErr := QueryBinaryVersion(ctx, tmpName)
		curVer, curErr := QueryBinaryVersion(ctx, target)
		if newErr != nil || (curErr == nil && CompareVersions(newVer, curVer) <= 0) {
			// Keep the current managed core; align its mtime so this check is not repeated.
			_ = os.Chtimes(target, time.Now(), li.ModTime())
			return
		}
	}
	_ = os.Chtimes(tmpName, time.Now(), li.ModTime())
	if os.Rename(tmpName, target) == nil {
		keep = true
	}
}

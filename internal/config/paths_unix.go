//go:build !windows

package config

import (
	"path/filepath"
	"strings"
)

func resolvePlatformUserPaths() (Paths, bool, error) {
	return Paths{}, false, nil
}

// IsPortableMode reports whether portable co-located storage is active (Windows only).
func IsPortableMode() bool {
	return false
}

// WebView2UserDataDir returns the dedicated WebView2 cache directory (unused on Unix).
func WebView2UserDataDir(p Paths) string {
	return filepath.Join(filepath.Dir(strings.TrimRight(p.DataDir, string(filepath.Separator))), "webview2")
}

// SamePath reports whether two filesystem paths refer to the same clean path (case-sensitive on Unix).
func sameCleanPath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}

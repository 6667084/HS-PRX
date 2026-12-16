package singbox

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/6667084/HS-PRX/internal/fileutil"
)

const (
	SourceCustom  = "custom"
	SourceManaged = "managed"
	SourceBundled = "bundled"
	SourceSystem  = "system"
)

const (
	// CoreBinaryName is the base file / process name of the bundled and managed proxy core (an
	// unmodified upstream sing-box release installed under a neutral name).
	CoreBinaryName = "hs-prx-core"
	// LegacyCoreBinaryName is the pre-1.11 file name, which is also the upstream release name.
	LegacyCoreBinaryName = "sing-box"
)

// CoreBinaryFilename returns the platform-specific executable file name ("hs-prx-core.exe" on Windows).
func CoreBinaryFilename() string {
	if runtime.GOOS == "windows" {
		return CoreBinaryName + ".exe"
	}
	return CoreBinaryName
}

// LegacyCoreBinaryFilename returns the platform-specific upstream executable name.
func LegacyCoreBinaryFilename() string {
	if runtime.GOOS == "windows" {
		return LegacyCoreBinaryName + ".exe"
	}
	return LegacyCoreBinaryName
}

// BundledRuleFilenames lists the default .srs rule-sets pre-packaged in installers.
var BundledRuleFilenames = []string{
	RuleGeositePvt + ".srs",
	RuleGeositeGgl + ".srs",
	RuleGeositeCN + ".srs",
	RuleGeositeTLDCN + ".srs",
	RuleGeositeApple + ".srs",
	RuleGeositeNotCN + ".srs",
	RuleGeositeAds + ".srs",
	RuleGeoIPCN + ".srs",
}

type BinaryInfo struct {
	Path    string `json:"path"`
	Source  string `json:"source"`
	Version string `json:"version,omitempty"`
}

type versionCacheKey struct {
	path string
	id   fileutil.FileID
}

var (
	versionCacheMu sync.RWMutex
	versionCache   = map[versionCacheKey]string{}

	// executablePathFn is a test hook over os.Executable.
	executablePathFn = os.Executable
)

func cachedBinaryVersion(ctx context.Context, binPath string) (string, error) {
	id, err := fileutil.FileIdentity(binPath)
	if err != nil {
		return "", err
	}
	key := versionCacheKey{
		path: binPath,
		id:   id,
	}
	versionCacheMu.RLock()
	if ver, ok := versionCache[key]; ok {
		versionCacheMu.RUnlock()
		return ver, nil
	}
	versionCacheMu.RUnlock()

	ver, err := QueryBinaryVersion(ctx, binPath)
	if err != nil {
		return "", err
	}
	versionCacheMu.Lock()
	if len(versionCache) > 64 {
		versionCache = map[versionCacheKey]string{}
	}
	versionCache[key] = ver
	versionCacheMu.Unlock()
	return ver, nil
}

func executableDirs() []string {
	exe, err := executablePathFn()
	if err != nil || strings.TrimSpace(exe) == "" {
		return nil
	}
	var dirs []string
	seen := map[string]struct{}{}
	add := func(p string) {
		d := filepath.Clean(filepath.Dir(p))
		if d == "" || d == "." {
			return
		}
		if _, ok := seen[d]; ok {
			return
		}
		seen[d] = struct{}{}
		dirs = append(dirs, d)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		add(resolved)
	}
	add(exe)
	return dirs
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Ext(path), ".exe")
	}
	return info.Mode().Perm()&0o111 != 0
}

// bundledDir is a directory that may hold the installer-bundled core.
type bundledDir struct {
	dir string
	// renameOK marks directories that belong to HS-PRX alone (…/lib/hs-prx, HS_PRX_BUNDLED_DIR),
	// where a legacy "sing-box" file may be renamed in place. The executable's own directory can be
	// a shared bin directory (/usr/local/bin) or a signed macOS .app bundle, so it is never modified.
	renameOK bool
}

func bundledDirsStrict(strictSystem bool) []bundledDir {
	if !strictSystem {
		if overrideDir := strings.TrimSpace(os.Getenv("HS_PRX_BUNDLED_DIR")); overrideDir != "" {
			return []bundledDir{{dir: overrideDir, renameOK: true}}
		}
	}
	var dirs []bundledDir
	for _, dir := range executableDirs() {
		// macOS: HS-PRX.app/Contents/MacOS/<core> ; Windows/Linux: <dir>/<core> ; FHS: ../lib/hs-prx/<core>
		dirs = append(dirs,
			bundledDir{dir: dir},
			bundledDir{dir: filepath.Clean(filepath.Join(dir, "..", "Resources", "bin"))},
			bundledDir{dir: filepath.Clean(filepath.Join(dir, "..", "lib", "hs-prx")), renameOK: true},
		)
	}
	if runtime.GOOS == "linux" {
		dirs = append(dirs, bundledDir{dir: "/usr/lib/hs-prx", renameOK: true})
	}
	seen := map[string]struct{}{}
	out := dirs[:0]
	for _, d := range dirs {
		if _, ok := seen[d.dir]; ok {
			continue
		}
		seen[d.dir] = struct{}{}
		out = append(out, d)
	}
	return out
}

func bundledDirs() []bundledDir {
	return bundledDirsStrict(false)
}

// FindBundledBinary locates the proxy core (hs-prx-core[.exe]) pre-packaged alongside the HS-PRX installer.
// If HS_PRX_BUNDLED_DIR is set, only that directory is searched (useful for isolated tests/custom layouts).
// Legacy "sing-box" file names are never returned; see adoptLegacyCores.
func FindBundledBinary() string {
	return findBundledBinaryStrict(false)
}

func findBundledBinaryStrict(strictSystem bool) string {
	name := CoreBinaryFilename()
	for _, d := range bundledDirsStrict(strictSystem) {
		if p := filepath.Join(d.dir, name); isExecutableFile(p) {
			return p
		}
	}
	return ""
}

// findLegacyBundledBinary returns the first bundled core still using the pre-1.11 file name.
func findLegacyBundledBinary() (string, bool) {
	name := LegacyCoreBinaryFilename()
	for _, d := range bundledDirs() {
		if p := filepath.Join(d.dir, name); isExecutableFile(p) {
			return p, d.renameOK
		}
	}
	return "", false
}

// FindBundledRulesDir locates a directory containing pre-packaged .srs rule-sets.
func FindBundledRulesDir() string {
	if overrideDir := strings.TrimSpace(os.Getenv("HS_PRX_BUNDLED_DIR")); overrideDir != "" {
		d := filepath.Join(overrideDir, "rules")
		if dirHasAnyValidSRS(d) {
			return d
		}
		return ""
	}

	var candidates []string
	for _, dir := range executableDirs() {
		// macOS: HS-PRX.app/Contents/Resources/rules ; Linux tarball: <dir>/rules ; FHS: ../share/hs-prx/rules
		candidates = append(candidates,
			filepath.Clean(filepath.Join(dir, "..", "Resources", "rules")),
			filepath.Join(dir, "rules"),
			filepath.Clean(filepath.Join(dir, "..", "share", "hs-prx", "rules")),
		)
	}
	if runtime.GOOS == "linux" {
		candidates = append(candidates, "/usr/share/hs-prx/rules")
	}

	seen := map[string]struct{}{}
	for _, d := range candidates {
		if _, ok := seen[d]; ok {
			continue
		}
		seen[d] = struct{}{}
		if dirHasAnyValidSRS(d) {
			return d
		}
	}
	return ""
}

func isValidSRSFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() < 16 {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var magic [3]byte
	if _, err := f.Read(magic[:]); err != nil {
		return false
	}
	return bytes.Equal(magic[:], []byte("SRS"))
}

func dirHasAnyValidSRS(dir string) bool {
	for _, name := range BundledRuleFilenames {
		if isValidSRSFile(filepath.Join(dir, name)) {
			return true
		}
	}
	return false
}

// SeedBundledRules copies any missing or corrupted default .srs rule-sets from the installer's
// bundled rules directory into rulesDir without overwriting existing valid user/updated files.
func SeedBundledRules(rulesDir string) ([]string, error) {
	srcDir := FindBundledRulesDir()
	if srcDir == "" || strings.TrimSpace(rulesDir) == "" {
		return nil, nil
	}
	if err := os.MkdirAll(rulesDir, 0o700); err != nil {
		return nil, fmt.Errorf("create rules dir %s: %w", rulesDir, err)
	}
	// If rulesDir is already the bundled directory itself, do nothing.
	if absSrc, err1 := filepath.Abs(srcDir); err1 == nil {
		if absDst, err2 := filepath.Abs(rulesDir); err2 == nil && absSrc == absDst {
			return nil, nil
		}
	}

	var seeded []string
	for _, name := range BundledRuleFilenames {
		dst := filepath.Join(rulesDir, name)
		if isValidSRSFile(dst) {
			continue
		}
		src := filepath.Join(srcDir, name)
		if !isValidSRSFile(src) {
			continue
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return seeded, fmt.Errorf("read bundled rule %s: %w", src, err)
		}
		if err := writeFileAtomic(dst, data, 0o644); err != nil {
			return seeded, fmt.Errorf("seed rule %s: %w", dst, err)
		}
		seeded = append(seeded, name)
	}
	return seeded, nil
}

// CompareVersions compares two semver-like strings (e.g. "1.14.6" vs "1.14.10", "1.14.6-rc.1" < "1.14.6").
// Returns -1 if a < b, 0 if a == b, +1 if a > b.
func CompareVersions(a, b string) int {
	aCore, aPre := splitSemver(a)
	bCore, bPre := splitSemver(b)

	n := len(aCore)
	if len(bCore) > n {
		n = len(bCore)
	}
	for i := 0; i < n; i++ {
		var av, bv int
		if i < len(aCore) {
			av = aCore[i]
		}
		if i < len(bCore) {
			bv = bCore[i]
		}
		if av < bv {
			return -1
		}
		if av > bv {
			return 1
		}
	}

	// Stable release > prerelease of same core version.
	if aPre == "" && bPre == "" {
		return 0
	}
	if aPre == "" {
		return 1
	}
	if bPre == "" {
		return -1
	}

	aParts := strings.Split(aPre, ".")
	bParts := strings.Split(bPre, ".")
	m := len(aParts)
	if len(bParts) < m {
		m = len(bParts)
	}
	for i := 0; i < m; i++ {
		if aParts[i] == bParts[i] {
			continue
		}
		an, aErr := strconv.Atoi(aParts[i])
		bn, bErr := strconv.Atoi(bParts[i])
		if aErr == nil && bErr == nil {
			if an < bn {
				return -1
			}
			return 1
		}
		if aParts[i] < bParts[i] {
			return -1
		}
		return 1
	}
	if len(aParts) < len(bParts) {
		return -1
	}
	if len(aParts) > len(bParts) {
		return 1
	}
	return 0
}

func splitSemver(raw string) ([]int, string) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	pre := ""
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = s[idx+1:]
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	nums := make([]int, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			continue
		}
		// Extract leading digits in case a suffix is attached.
		end := 0
		for end < len(p) && p[end] >= '0' && p[end] <= '9' {
			end++
		}
		if end == 0 {
			nums = append(nums, 0)
			continue
		}
		v, _ := strconv.Atoi(p[:end])
		nums = append(nums, v)
	}
	return nums, pre
}

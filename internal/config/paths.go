package config

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
)

// System-wide directories used by the root-run Linux service (deb/rpm packages and
// `hs-prx daemon install --system` as root). They are package-level variables so tests can
// point them at a temporary directory; production code must never reassign them.
var (
	SystemConfigDir = "/etc/hs-prx"
	SystemDataDir   = "/var/lib/hs-prx"
)

// Test hooks (never reassigned in production code).
var (
	pathsGOOS      = runtime.GOOS
	pathsGeteuid   = os.Geteuid
	pathsUserHome  = os.UserHomeDir
	pathsPasswdDir = func() (string, error) {
		u, err := user.Current()
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(u.HomeDir) == "" {
			return "", errors.New("passwd entry has no home directory")
		}
		return u.HomeDir, nil
	}
)

// PathsFromDirs derives the full path layout from a config directory and a data directory.
func PathsFromDirs(cfgDir, dataDir string) Paths {
	return Paths{
		ConfigDir:  cfgDir,
		ConfigFile: filepath.Join(cfgDir, "config.json"),
		DataDir:    dataDir,
		BinDir:     filepath.Join(dataDir, "bin"),
		RulesDir:   filepath.Join(dataDir, "rules"),
		RuntimeDir: filepath.Join(dataDir, "runtime"),
		LogFile:    filepath.Join(dataDir, "hs-prx.log"),
		StateFile:  filepath.Join(dataDir, "updater-state.json"),
	}
}

// SystemPaths returns the fixed system-wide layout (/etc/hs-prx + /var/lib/hs-prx).
func SystemPaths() Paths {
	return PathsFromDirs(SystemConfigDir, SystemDataDir)
}

// Scope identifiers for explicit CLI/service directory selection.
const (
	ScopeAuto   = ""
	ScopeUser   = "user"
	ScopeSystem = "system"
)

// IsSystemPaths reports whether p is the fixed system-wide layout.
func IsSystemPaths(p Paths) bool {
	return sameCleanPath(p.ConfigDir, SystemConfigDir) &&
		sameCleanPath(p.DataDir, SystemDataDir)
}

// HasPathEnvOverride reports whether HS_PRX_CONFIG_DIR or HS_PRX_DATA_DIR is set.
func HasPathEnvOverride() bool {
	return strings.TrimSpace(os.Getenv("HS_PRX_CONFIG_DIR")) != "" ||
		strings.TrimSpace(os.Getenv("HS_PRX_DATA_DIR")) != ""
}

// resolveHomeDir returns the current user's home directory, falling back to the passwd
// database when $HOME is not defined (e.g. a systemd system service without Environment=HOME).
func resolveHomeDir() (string, error) {
	if home, err := pathsUserHome(); err == nil && strings.TrimSpace(home) != "" {
		return home, nil
	}
	if home, err := pathsPasswdDir(); err == nil && strings.TrimSpace(home) != "" {
		return home, nil
	}
	return "", errors.New("无法确定用户主目录：请设置 HOME，或同时设置 HS_PRX_CONFIG_DIR 与 HS_PRX_DATA_DIR")
}

func homePaths(home string) Paths {
	cfgDir := filepath.Join(home, ".config", "hs-prx")
	var dataDir string
	if pathsGOOS == "darwin" {
		dataDir = filepath.Join(home, "Library", "Application Support", "hs-prx")
	} else if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
		dataDir = filepath.Join(xdg, "hs-prx")
	} else {
		dataDir = filepath.Join(home, ".local", "share", "hs-prx")
	}
	return PathsFromDirs(cfgDir, dataDir)
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// systemDirsActive reports whether a root process on Linux without path overrides should use
// the system-wide layout, so the command line and the packaged service share one config:
//   - /etc/hs-prx/config.json exists (service already initialised or migration done), or
//   - /etc/hs-prx exists (created by the deb/rpm package or `daemon install --system`) and the
//     legacy home layout has no config yet (fresh package install, before the first service start).
//
// Script installs that never created /etc/hs-prx keep the original home layout.
func systemDirsActive(home string) bool {
	if pathsGOOS != "linux" || pathsGeteuid() != 0 {
		return false
	}
	sys := SystemPaths()
	if fileExists(sys.ConfigFile) {
		return true
	}
	if !dirExists(sys.ConfigDir) {
		return false
	}
	if strings.TrimSpace(home) == "" {
		return true
	}
	return !fileExists(homePaths(home).ConfigFile)
}

// ResolvePaths resolves the config/data layout using default scope rules.
func ResolvePaths() (Paths, error) {
	return ResolvePathsForScope(ScopeAuto)
}

// ResolvePathsForScope resolves the config/data layout with an optional explicit scope ("user" or "system").
// Precedence:
//  1. HS_PRX_CONFIG_DIR / HS_PRX_DATA_DIR (when both are set no home directory is needed at all,
//     so containers and isolated tests always stay strictly isolated);
//  2. explicit scope == "system" -> fixed system-wide layout (/etc/hs-prx on Linux, %ProgramData%\HS-PRX on Windows);
//  3. on Linux root with ScopeAuto -> system-wide layout if active (see systemDirsActive);
//  4. on Windows -> per-user LocalAppData (or explicit portable marker directory);
//  5. on Unix -> per-user home layout ($HOME, falling back to the passwd database).
func ResolvePathsForScope(scope string) (Paths, error) {
	scope = strings.ToLower(strings.TrimSpace(scope))
	cfgDir := strings.TrimSpace(os.Getenv("HS_PRX_CONFIG_DIR"))
	dataDir := strings.TrimSpace(os.Getenv("HS_PRX_DATA_DIR"))
	if cfgDir != "" && dataDir != "" {
		return PathsFromDirs(cfgDir, dataDir), nil
	}

	if scope == ScopeSystem {
		sys := SystemPaths()
		if cfgDir == "" {
			cfgDir = sys.ConfigDir
		}
		if dataDir == "" {
			dataDir = sys.DataDir
		}
		return PathsFromDirs(cfgDir, dataDir), nil
	}

	if pathsGOOS == "windows" {
		up, ok, err := resolvePlatformUserPaths()
		if err != nil {
			return Paths{}, err
		}
		if ok {
			if cfgDir == "" {
				cfgDir = up.ConfigDir
			}
			if dataDir == "" {
				dataDir = up.DataDir
			}
			return PathsFromDirs(cfgDir, dataDir), nil
		}
	}

	home, homeErr := resolveHomeDir()
	if scope != ScopeUser && cfgDir == "" && dataDir == "" && systemDirsActive(home) {
		return SystemPaths(), nil
	}
	if homeErr != nil {
		// Root on Linux always has a well-defined fallback even without HOME/passwd.
		if pathsGOOS == "linux" && pathsGeteuid() == 0 {
			sys := SystemPaths()
			if cfgDir == "" {
				cfgDir = sys.ConfigDir
			}
			if dataDir == "" {
				dataDir = sys.DataDir
			}
			return PathsFromDirs(cfgDir, dataDir), nil
		}
		return Paths{}, homeErr
	}

	hp := homePaths(home)
	if cfgDir == "" {
		cfgDir = hp.ConfigDir
	}
	if dataDir == "" {
		dataDir = hp.DataDir
	}
	return PathsFromDirs(cfgDir, dataDir), nil
}

package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Migration outcome reasons (stable identifiers for --json consumers and package scripts).
const (
	MigrateReasonMigrated      = "migrated"
	MigrateReasonAlreadyDone   = "already_migrated"
	MigrateReasonNoLegacy      = "no_legacy_data"
	MigrateReasonNotApplicable = "not_applicable"
	MigrateReasonLegacyUnit    = "legacy_unit_in_use"
	MigrateReasonNeeded        = "needed"
)

// MigratedMarkerName is written into the legacy config directory after a successful migration.
const MigratedMarkerName = "MIGRATED.txt"

// SystemUnitOverridePath is the admin/script-generated systemd unit that shadows the packaged one.
// It is a variable only so tests can point it at a temporary file.
var SystemUnitOverridePath = "/etc/systemd/system/hs-prx.service"

// MigrationResult reports what `hs-prx daemon migrate` did (or would do).
type MigrationResult struct {
	Migrated      bool   `json:"migrated"`
	Needed        bool   `json:"needed"`
	Reason        string `json:"reason"`
	FromConfigDir string `json:"from_config_dir,omitempty"`
	FromDataDir   string `json:"from_data_dir,omitempty"`
	ToConfigDir   string `json:"to_config_dir,omitempty"`
	ToDataDir     string `json:"to_data_dir,omitempty"`
	Files         int    `json:"files"`
	Message       string `json:"message"`
}

// migrateCommitHook is a test hook invoked before each commit step ("data", "config").
var migrateCommitHook func(step string) error

// LegacyRootPaths returns the pre-1.11 layout a root-run service used
// (/root/.config/hs-prx + /root/.local/share/hs-prx), derived from root's passwd home
// and falling back to $HOME.
func LegacyRootPaths() (Paths, error) {
	home, err := pathsPasswdDir()
	if err != nil || strings.TrimSpace(home) == "" {
		home, err = pathsUserHome()
	}
	if err != nil || strings.TrimSpace(home) == "" {
		return Paths{}, errors.New("无法确定 root 主目录")
	}
	return PathsFromDirs(
		filepath.Join(home, ".config", "hs-prx"),
		filepath.Join(home, ".local", "share", "hs-prx"),
	), nil
}

// legacyUnitPinsOtherDirs reports whether a script-generated unit in /etc/systemd/system still pins
// HS_PRX_CONFIG_DIR to something other than the system directory. Migrating in that situation
// would leave the service on the old directory while the root command line switches to the new
// one, so automatic migration is skipped until `hs-prx daemon install --system` rewrites the unit.
func legacyUnitPinsOtherDirs() bool {
	data, err := os.ReadFile(SystemUnitOverridePath)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		idx := strings.Index(line, "HS_PRX_CONFIG_DIR=")
		if idx < 0 || strings.HasPrefix(line, "#") {
			continue
		}
		val := strings.Trim(strings.TrimSpace(line[idx+len("HS_PRX_CONFIG_DIR="):]), `"'`)
		return filepath.Clean(val) != filepath.Clean(SystemConfigDir)
	}
	return false
}

// MigrateRootToSystemDirs moves a root-run Linux installation from the legacy home layout to the
// system-wide layout. It is a no-op (with an explanatory result) when not root on Linux, when a
// path override is in effect, when the system directory already holds a config, or when there is
// nothing to migrate. dryRun only reports whether a migration is needed. ignoreLegacyUnit skips
// the "script-generated unit still pins the old directory" guard (used by `daemon install
// --system`, which rewrites that unit right after).
func MigrateRootToSystemDirs(dryRun, ignoreLegacyUnit bool) (MigrationResult, error) {
	if pathsGOOS != "linux" || pathsGeteuid() != 0 {
		return MigrationResult{
			Reason:  MigrateReasonNotApplicable,
			Message: "仅 Linux 下以 root 运行的系统级服务需要迁移，当前环境无需处理",
		}, nil
	}
	if HasPathEnvOverride() {
		return MigrationResult{
			Reason:  MigrateReasonNotApplicable,
			Message: "已通过 HS_PRX_CONFIG_DIR / HS_PRX_DATA_DIR 指定目录，无需迁移",
		}, nil
	}
	sys := SystemPaths()
	legacy, err := LegacyRootPaths()
	if err != nil {
		if fileExists(sys.ConfigFile) {
			return MigrationResult{Reason: MigrateReasonAlreadyDone, ToConfigDir: sys.ConfigDir, ToDataDir: sys.DataDir,
				Message: "系统目录已有配置，无需迁移：" + sys.ConfigDir}, nil
		}
		return MigrationResult{Reason: MigrateReasonNoLegacy, ToConfigDir: sys.ConfigDir, ToDataDir: sys.DataDir,
			Message: "未找到旧版配置目录，无需迁移"}, nil
	}
	if !fileExists(sys.ConfigFile) && fileExists(legacy.ConfigFile) && !ignoreLegacyUnit && legacyUnitPinsOtherDirs() {
		return MigrationResult{
			Reason:        MigrateReasonLegacyUnit,
			FromConfigDir: legacy.ConfigDir,
			FromDataDir:   legacy.DataDir,
			ToConfigDir:   sys.ConfigDir,
			ToDataDir:     sys.DataDir,
			Message: fmt.Sprintf("检测到 %s（脚本安装生成的服务单元）仍指向旧目录，已跳过迁移以保持服务与命令行一致；"+
				"如需切换到系统目录，请执行 hs-prx daemon install --system", SystemUnitOverridePath),
		}, nil
	}
	if dryRun {
		return migrationPlan(legacy, sys), nil
	}
	return MigrateDirs(legacy, sys)
}

func migrationPlan(legacy, sys Paths) MigrationResult {
	res := MigrationResult{
		FromConfigDir: legacy.ConfigDir,
		FromDataDir:   legacy.DataDir,
		ToConfigDir:   sys.ConfigDir,
		ToDataDir:     sys.DataDir,
	}
	switch {
	case fileExists(sys.ConfigFile):
		res.Reason = MigrateReasonAlreadyDone
		res.Message = "系统目录已有配置，无需迁移：" + sys.ConfigDir
	case !fileExists(legacy.ConfigFile):
		res.Reason = MigrateReasonNoLegacy
		res.Message = "未找到旧版配置（" + legacy.ConfigFile + "），无需迁移"
	default:
		res.Needed = true
		res.Reason = MigrateReasonNeeded
		res.Message = fmt.Sprintf("需要迁移：%s → %s，%s → %s", legacy.ConfigDir, sys.ConfigDir, legacy.DataDir, sys.DataDir)
	}
	return res
}

// MigrateDirs copies config and data (nodes, stats, rules, updated core, logs) from the legacy
// layout to the target layout. Guarantees:
//   - idempotent: once target config.json exists nothing is touched again;
//   - never overwrites anything that already exists in the target;
//   - the legacy directories are only read (plus a MIGRATED.txt note on success), never removed;
//   - everything is staged in a temporary directory inside the target and renamed into place,
//     config.json last, so a failure leaves neither a half-written target nor a target config;
//   - runtime/ (pid, listen file, desktop key) and transient temp files are not migrated.
func MigrateDirs(legacy, target Paths) (MigrationResult, error) {
	res := migrationPlan(legacy, target)
	if !res.Needed {
		return res, nil
	}
	// Serialise concurrent migrations (package postinstall vs. an admin running `daemon migrate`):
	// lock the legacy config directory itself and re-check the plan under the lock.
	unlock, err := lockDirExclusive(legacy.ConfigDir, 60*time.Second)
	if err != nil {
		return res, fmt.Errorf("获取迁移锁失败：%w", err)
	}
	defer unlock()
	if res = migrationPlan(legacy, target); !res.Needed {
		return res, nil
	}

	createdCfgDir, err := ensureDir0700(target.ConfigDir)
	if err != nil {
		return res, fmt.Errorf("创建系统配置目录失败：%w", err)
	}
	createdDataDir, err := ensureDir0700(target.DataDir)
	if err != nil {
		if createdCfgDir {
			_ = os.Remove(target.ConfigDir)
		}
		return res, fmt.Errorf("创建系统数据目录失败：%w", err)
	}
	removeStaleStages(target.ConfigDir)
	removeStaleStages(target.DataDir)

	cfgStage, err := os.MkdirTemp(target.ConfigDir, migrateStagePrefix)
	if err != nil {
		return res, fmt.Errorf("创建迁移暂存目录失败：%w", err)
	}
	dataStage, err := os.MkdirTemp(target.DataDir, migrateStagePrefix)
	if err != nil {
		_ = os.RemoveAll(cfgStage)
		return res, fmt.Errorf("创建迁移暂存目录失败：%w", err)
	}

	var moved []string
	committed := false
	defer func() {
		_ = os.RemoveAll(cfgStage)
		_ = os.RemoveAll(dataStage)
		if committed {
			return
		}
		for i := len(moved) - 1; i >= 0; i-- {
			_ = os.RemoveAll(moved[i])
		}
		if createdDataDir {
			_ = os.Remove(target.DataDir)
		}
		if createdCfgDir {
			_ = os.Remove(target.ConfigDir)
		}
	}()

	files := 0
	n, err := copyTree(legacy.ConfigDir, cfgStage, func(rel string, _ os.FileInfo) bool {
		return rel == MigratedMarkerName || isTransientName(filepath.Base(rel))
	})
	if err != nil {
		return res, fmt.Errorf("复制配置目录失败：%w", err)
	}
	files += n
	if dirExists(legacy.DataDir) {
		n, err = copyTree(legacy.DataDir, dataStage, func(rel string, _ os.FileInfo) bool {
			return rel == "runtime" || isTransientName(filepath.Base(rel))
		})
		if err != nil {
			return res, fmt.Errorf("复制数据目录失败：%w", err)
		}
		files += n
	}
	stagedCfg := filepath.Join(cfgStage, "config.json")
	if !fileExists(stagedCfg) {
		return res, errors.New("迁移暂存目录缺少 config.json")
	}
	if err := os.Chmod(stagedCfg, 0o600); err != nil {
		return res, err
	}

	// Commit: data first, config directory entries next, config.json last (it is the "done" marker).
	if migrateCommitHook != nil {
		if err := migrateCommitHook("data"); err != nil {
			return res, err
		}
	}
	if err := commitStage(dataStage, target.DataDir, "", &moved); err != nil {
		return res, fmt.Errorf("写入系统数据目录失败：%w", err)
	}
	if migrateCommitHook != nil {
		if err := migrateCommitHook("config"); err != nil {
			return res, err
		}
	}
	if err := commitStage(cfgStage, target.ConfigDir, "config.json", &moved); err != nil {
		return res, fmt.Errorf("写入系统配置目录失败：%w", err)
	}
	if err := os.Rename(stagedCfg, target.ConfigFile); err != nil {
		return res, fmt.Errorf("写入系统配置文件失败：%w", err)
	}
	committed = true
	syncDirBestEffort(target.ConfigDir)
	syncDirBestEffort(target.DataDir)

	note := fmt.Sprintf("HS-PRX 的配置与数据已于 %s 迁移到系统目录，本目录仅作回滚备份保留，服务不再读取。\n\n"+
		"  配置：%s  →  %s\n  数据：%s  →  %s\n\n"+
		"确认新版本运行正常后可手动删除旧目录。如需回滚到旧版本，停止服务后恢复使用本目录即可。\n",
		time.Now().Format("2006-01-02 15:04:05"), legacy.ConfigDir, target.ConfigDir, legacy.DataDir, target.DataDir)
	_ = os.WriteFile(filepath.Join(legacy.ConfigDir, MigratedMarkerName), []byte(note), 0o600)

	res.Migrated = true
	res.Needed = false
	res.Reason = MigrateReasonMigrated
	res.Files = files
	res.Message = fmt.Sprintf("已迁移 %d 个文件：%s → %s，%s → %s（旧目录已保留，可用于回滚）",
		files, legacy.ConfigDir, target.ConfigDir, legacy.DataDir, target.DataDir)
	if p := homeCoreBinaryPath(target.ConfigFile); p != "" {
		res.Message += fmt.Sprintf("。注意：配置中的自定义内核路径 core_binary_path=%s 位于用户主目录，"+
			"系统服务（ProtectHome=yes）无法访问，请将内核移到 /usr/local/lib/hs-prx 等位置后修改该项，或清空该项使用内置内核", p)
	}
	return res, nil
}

// HomeDirPath reports whether p lies below /root, /home or /run/user, which the hardened system
// service cannot see (ProtectHome=yes).
func HomeDirPath(p string) bool {
	clean := filepath.Clean(strings.TrimSpace(p))
	for _, root := range []string{"/root", "/home", "/run/user"} {
		if clean == root || strings.HasPrefix(clean, root+"/") {
			return true
		}
	}
	return false
}

// homeCoreBinaryPath returns updates.core_binary_path from a config file when it points below a
// home directory ("" otherwise).
func homeCoreBinaryPath(configFile string) string {
	data, err := os.ReadFile(configFile)
	if err != nil {
		return ""
	}
	var partial struct {
		Updates struct {
			CoreBinaryPath string `json:"core_binary_path"`
		} `json:"updates"`
	}
	if json.Unmarshal(data, &partial) != nil {
		return ""
	}
	if p := strings.TrimSpace(partial.Updates.CoreBinaryPath); p != "" && HomeDirPath(p) {
		return p
	}
	return ""
}

// lockDirExclusive takes an exclusive flock on a directory (retrying until timeout).
func lockDirExclusive(dir string, timeout time.Duration) (func(), error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() {
				_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
				_ = f.Close()
			}, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) || time.Now().After(deadline) {
			_ = f.Close()
			return nil, err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

const migrateStagePrefix = ".migrate-"

func isTransientName(name string) bool {
	for _, p := range []string{
		migrateStagePrefix, ".app-update-", ".pkg-update-", ".upd-tmp-", ".sb-tmp-", ".sing-box-new-", ".core-new-",
		".core-adopt-", ".hs-prx-tmp-", ".hs-prx-rt-", ".stats-tmp-", ".geoip-tmp-", ".config.lock",
	} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return name == "relaunch.log" || strings.HasSuffix(name, ".lock")
}

func ensureDir0700(dir string) (created bool, err error) {
	if info, statErr := os.Stat(dir); statErr == nil {
		if !info.IsDir() {
			return false, fmt.Errorf("%s 不是目录", dir)
		}
		if info.Mode().Perm() != 0o700 {
			return false, os.Chmod(dir, 0o700)
		}
		return false, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}
	return true, os.Chmod(dir, 0o700)
}

func removeStaleStages(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), migrateStagePrefix) {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}

// commitStage renames every entry of stage into target without ever overwriting: when target
// already has a directory of the same name the move recurses into it (so an empty bin/ or rules/
// created by an earlier start still receives the migrated files), any other existing entry wins.
// The top-level entry named last (if any) is left for the caller.
func commitStage(stage, target, last string, moved *[]string) error {
	entries, err := os.ReadDir(stage)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() == last {
			continue
		}
		src := filepath.Join(stage, e.Name())
		dst := filepath.Join(target, e.Name())
		if info, err := os.Lstat(dst); err == nil {
			if info.IsDir() && e.IsDir() {
				if err := commitStage(src, dst, "", moved); err != nil {
					return err
				}
			}
			continue
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := os.Rename(src, dst); err != nil {
			return err
		}
		*moved = append(*moved, dst)
	}
	return nil
}

// copyTree copies src into the existing directory dst, preserving modes, mtimes, symlinks and
// (best-effort, when permitted) ownership. skip is consulted with the slash-relative path.
func copyTree(src, dst string, skip func(rel string, info os.FileInfo) bool) (int, error) {
	files := 0
	err := filepath.Walk(src, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if skip != nil && skip(filepath.ToSlash(rel), info) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			if err := os.Symlink(link, target); err != nil {
				return err
			}
		case info.IsDir():
			if err := os.Mkdir(target, 0o700); err != nil && !os.IsExist(err) {
				return err
			}
			if err := os.Chmod(target, info.Mode().Perm()|0o700); err != nil {
				return err
			}
			copyOwner(info, target)
			return nil
		case info.Mode().IsRegular():
			if err := copyRegularFile(path, target, info); err != nil {
				return err
			}
			files++
		default:
			// Sockets, FIFOs and devices are runtime artefacts; never migrate them.
			return nil
		}
		copyOwner(info, target)
		return nil
	})
	return files, err
}

func copyRegularFile(src, dst string, info os.FileInfo) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Chmod(info.Mode().Perm()); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chtimes(dst, info.ModTime(), info.ModTime())
}

func copyOwner(info os.FileInfo, target string) {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		_ = os.Lchown(target, int(st.Uid), int(st.Gid))
	}
}

func syncDirBestEffort(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

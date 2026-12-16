package daemon

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/6667084/HS-PRX/internal/config"
)

const (
	MacOSSystemLabel = "io.hsprx.daemon"
	MacOSUserLabel   = "io.hsprx.tray"
	macosLabel       = MacOSSystemLabel
	linuxUnit        = "hs-prx.service"

	linuxSystemUnitDir = "/etc/systemd/system"
	// PackagedBinaryPath is where the deb/rpm packages install the executable.
	PackagedBinaryPath = "/usr/bin/hs-prx"
)

// packagedSystemUnitPaths lists where deb/rpm packages ship the system unit (vendor unit dirs).
var packagedSystemUnitPaths = []string{
	"/usr/lib/systemd/system/" + linuxUnit,
	"/lib/systemd/system/" + linuxUnit,
}

// systemctlRun executes systemctl (test hook).
var systemctlRun = func(args ...string) ([]byte, error) {
	return exec.Command("systemctl", args...).CombinedOutput()
}

func macosLabelFor(system bool) string {
	if system {
		return MacOSSystemLabel
	}
	return MacOSUserLabel
}

func legacyMacOSUserServiceFilePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", MacOSSystemLabel+".plist"), nil
}

// ErrAuthCanceled is returned when the user cancels the native OS privilege authorization dialog.
var ErrAuthCanceled = errors.New("已取消管理员授权，未修改开机自启设置")

var reSafeUsername = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

type InstallOptions struct {
	Mode   string // "serve" (default) | "app" (desktop tray minimized on login)
	System bool   // Install system-wide LaunchDaemon (/Library/LaunchDaemons), systemd (/etc/systemd/system), or Windows SCM Service
	User   string // Target non-root user for system-wide daemon so config/data paths & permissions stay aligned
	// MemoryMax is an optional systemd MemoryMax= value (e.g. "512M", "1G", "80%"); Linux only.
	MemoryMax string
	// EnableTUN installs the Windows SCM Service under LocalSystem so sing-box Wintun TUN mode has kernel driver permission.
	// Default false uses least-privilege NT SERVICE\HS-PRX virtual service account. Windows only.
	EnableTUN bool
}

type Info struct {
	Platform        string `json:"platform"`
	Scope           string `json:"scope,omitempty"` // "" | "user" | "system" | "both"
	Mode            string `json:"mode,omitempty"`
	ServiceFile     string `json:"service_file"`
	ServiceAccount  string `json:"service_account,omitempty"`
	Installed       bool   `json:"installed"`
	Running         bool   `json:"running"`
	PID             int    `json:"pid,omitempty"`
	SystemInstalled bool   `json:"system_installed"`
	SystemRunning   bool   `json:"system_running"`
	SystemFile      string `json:"system_file,omitempty"`
	UserInstalled   bool   `json:"user_installed"`
	UserRunning     bool   `json:"user_running"`
	UserFile        string `json:"user_file,omitempty"`
	LingerEnabled   *bool  `json:"linger_enabled,omitempty"`
	RebootReady     bool   `json:"reboot_ready"`
	Warning         string `json:"warning,omitempty"`
	Detail          string `json:"detail,omitempty"`
}

func ServiceFilePath(system bool) (string, error) {
	switch runtime.GOOS {
	case "windows":
		if system {
			return WindowsSCMDisplayPath, nil
		}
		return WindowsRunDisplayPath, nil
	case "darwin":
		if system {
			return filepath.Join("/Library/LaunchDaemons", MacOSSystemLabel+".plist"), nil
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "Library", "LaunchAgents", MacOSUserLabel+".plist"), nil
	case "linux":
		if system {
			return filepath.Join("/etc/systemd/system", linuxUnit), nil
		}
		cfgHome := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
		if cfgHome == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			cfgHome = filepath.Join(home, ".config")
		}
		return filepath.Join(cfgHome, "systemd", "user", linuxUnit), nil
	default:
		return "", fmt.Errorf("当前操作系统 %s 不支持开机自启管理", runtime.GOOS)
	}
}

// WebSystemManageable reports whether system-level auto-start installation/uninstallation
// can execute directly from a headless Web API call without an interactive OS GUI prompt.
func WebSystemManageable() bool {
	if runtime.GOOS == "windows" {
		return isProcessElevated()
	}
	if runtime.GOOS != "linux" {
		return false
	}
	if os.Geteuid() != 0 {
		return false
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return false
	}
	st, err := os.Stat("/run/systemd/system")
	if err != nil || !st.IsDir() {
		return false
	}
	// Inside the hardened system unit (ProtectSystem=strict) /etc/systemd/system is read-only, so
	// auto-start management must be done from a terminal instead of failing half-way.
	return !SystemdUnitDirReadOnly()
}

// SystemdUnitDirReadOnly reports whether /etc/systemd/system exists but cannot be written by this
// process — typically because the service runs inside the systemd sandbox of the hardened unit.
func SystemdUnitDirReadOnly() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	if _, err := os.Stat(linuxSystemUnitDir); err != nil {
		return false
	}
	return !dirWritable(linuxSystemUnitDir)
}

// SandboxedSystemdHint is shown whenever an auto-start change is attempted from inside the
// hardened (read-only /etc) system service.
const SandboxedSystemdHint = "HS-PRX 服务运行在 systemd 安全沙箱中（ProtectSystem=strict），服务内无法修改开机自启配置；" +
	"请在服务器终端执行：sudo systemctl enable --now hs-prx（开启）或 sudo systemctl disable --now hs-prx（关闭）"

func isReadOnlyFSErr(err error) bool {
	return isReadOnlyFSError(err)
}

// InstallPrivileged installs user-level or system-level auto-start.
// When opts.System is true and the process is not running as root, it automatically displays
// the native OS administrator authorization dialog (macOS Touch ID / password sheet or Linux pkexec)
// and completes installation upon approval.
func InstallPrivileged(binPath string, paths config.Paths, opts InstallOptions) (Info, error) {
	if runtime.GOOS == "windows" {
		return installPrivilegedWindows(binPath, paths, opts)
	}
	if opts.Mode == "" {
		opts.Mode = "serve"
	}
	if opts.Mode != "serve" && opts.Mode != "app" {
		return Info{}, fmt.Errorf("无效的自启模式 %q（仅支持 serve 或 app）", opts.Mode)
	}
	if opts.System && opts.Mode == "app" {
		return Info{}, errors.New("系统级开机自启仅支持后台服务模式，登录后托盘自启无需管理员权限")
	}

	// Ensure user-owned directories exist BEFORE any privilege elevation so root never creates root-owned config dirs.
	if err := paths.Ensure(); err != nil {
		return Info{}, err
	}

	absBin, err := resolveExecutablePath(binPath)
	if err != nil {
		return Info{}, err
	}

	if !opts.System || isProcessElevated() {
		if _, err := Install(absBin, paths, opts); err != nil {
			return Info{}, err
		}
		return CombinedStatus()
	}

	targetUser := strings.TrimSpace(opts.User)
	if targetUser == "" {
		if u, err := user.Current(); err == nil {
			targetUser = u.Username
		}
	}
	if targetUser != "" && !reSafeUsername.MatchString(targetUser) {
		return Info{}, fmt.Errorf("无效的系统用户名 %q", targetUser)
	}

	// If a legacy user-level "serve" agent exists, cleanly remove it first so user & system background services never conflict.
	if usrInfo, err := Status(false); err == nil && usrInfo.Installed && usrInfo.Mode == "serve" {
		_, _ = Uninstall(false)
	}

	args := []string{
		"daemon", "install",
		"--system",
		"--mode", opts.Mode,
		"--config-dir", paths.ConfigDir,
		"--data-dir", paths.DataDir,
	}
	if targetUser != "" {
		args = append(args, "--user", targetUser)
	}
	if mm := strings.TrimSpace(opts.MemoryMax); mm != "" {
		args = append(args, "--memory-max", mm)
	}

	prompt := "HS-PRX 需要管理员权限，以配置系统级开机自动启动服务（系统重启后无需登录即可自动运行代理）。"
	if err := runElevatedHelper(absBin, args, prompt); err != nil {
		return Info{}, err
	}
	return CombinedStatus()
}

// UninstallPrivileged removes both user-level and system-level auto-start services.
// If a system-level service is installed and we are not root, it automatically prompts the native
// OS administrator authorization dialog to complete removal.
func UninstallPrivileged(binPath string) (Info, error) {
	if runtime.GOOS == "windows" {
		return uninstallPrivilegedWindows(binPath)
	}
	// Always uninstall user-level service first (no admin privilege required).
	_, _ = Uninstall(false)

	sysInfo, err := Status(true)
	if err == nil && sysInfo.Installed {
		if isProcessElevated() {
			if _, err := Uninstall(true); err != nil {
				return Info{}, err
			}
		} else {
			absBin, err := resolveExecutablePath(binPath)
			if err != nil {
				return Info{}, err
			}
			prompt := "HS-PRX 需要管理员权限，以卸载系统级开机自动启动服务。"
			if err := runElevatedHelper(absBin, []string{"daemon", "uninstall", "--system"}, prompt); err != nil {
				return Info{}, err
			}
		}
	}
	return CombinedStatus()
}

func runElevatedHelper(absBin string, args []string, prompt string) error {
	switch runtime.GOOS {
	case "darwin":
		parts := make([]string, 0, 1+len(args))
		parts = append(parts, shellQuote(absBin))
		for _, a := range args {
			parts = append(parts, shellQuote(a))
		}
		shellCmd := strings.Join(parts, " ")
		script := `on run argv
do shell script (item 1 of argv) with administrator privileges with prompt (item 2 of argv)
end run`
		out, err := exec.Command("osascript", "-e", script, shellCmd, prompt).CombinedOutput()
		if err != nil {
			txt := strings.TrimSpace(string(out))
			low := strings.ToLower(txt)
			if strings.Contains(low, "user canceled") || strings.Contains(txt, "(-128)") || strings.Contains(txt, "用户已取消") {
				return ErrAuthCanceled
			}
			if txt != "" {
				return fmt.Errorf("管理员授权执行失败：%s", txt)
			}
			return fmt.Errorf("管理员授权执行失败：%w", err)
		}
		return nil

	case "linux":
		if _, err := exec.LookPath("pkexec"); err != nil {
			return errors.New("未检测到系统图形授权工具（pkexec），请在终端使用 root 权限完成系统级自启配置")
		}
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return errors.New("当前无图形桌面会话，无法弹出授权窗口，请使用管理员权限执行配置")
		}
		cmdArgs := append([]string{absBin}, args...)
		out, err := exec.Command("pkexec", cmdArgs...).CombinedOutput()
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) && (exitErr.ExitCode() == 126 || exitErr.ExitCode() == 127) {
				return ErrAuthCanceled
			}
			txt := strings.TrimSpace(string(out))
			if txt != "" {
				return fmt.Errorf("管理员授权执行失败：%s", txt)
			}
			return fmt.Errorf("管理员授权执行失败：%w", err)
		}
		return nil

	default:
		return fmt.Errorf("当前操作系统 %s 不支持图形授权提权", runtime.GOOS)
	}
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func resolveExecutablePath(binPath string) (string, error) {
	absBin, err := filepath.Abs(binPath)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(absBin); err == nil && resolved != "" {
		absBin = resolved
	}
	info, err := os.Stat(absBin)
	if err != nil || info.IsDir() {
		return "", fmt.Errorf("无法定位可执行程序：%s", absBin)
	}
	return absBin, nil
}

func Install(binPath string, paths config.Paths, opts InstallOptions) (Info, error) {
	if opts.Mode == "" {
		opts.Mode = "serve"
	}
	if opts.Mode != "serve" && opts.Mode != "app" {
		return Info{}, fmt.Errorf("无效的自启模式 %q（仅支持 serve 或 app）", opts.Mode)
	}
	if runtime.GOOS == "windows" {
		if opts.MemoryMax != "" {
			return Info{}, errors.New("--memory-max 仅适用于 Linux systemd 服务")
		}
		return installWindows(binPath, paths, opts)
	}
	if opts.User != "" && !reSafeUsername.MatchString(opts.User) {
		return Info{}, fmt.Errorf("无效的系统用户名 %q", opts.User)
	}
	memoryMax, err := NormalizeMemoryMax(opts.MemoryMax)
	if err != nil {
		return Info{}, err
	}
	if memoryMax != "" && runtime.GOOS != "linux" {
		return Info{}, errors.New("--memory-max 仅适用于 Linux systemd 服务")
	}
	systemDirs := runtime.GOOS == "linux" && opts.System && os.Geteuid() == 0 && config.IsSystemPaths(paths)
	if systemDirs {
		// Root service on the fixed system layout: move a legacy /root installation over first
		// (stopping the running service for a consistent copy), then make sure the dirs exist.
		if _, err := MigrateSystemDirs(MigrateOptions{IgnoreLegacyUnit: true, NoRestart: true}); err != nil {
			return Info{}, err
		}
		if err := paths.Ensure(); err != nil {
			return Info{}, err
		}
	} else if !opts.System || os.Geteuid() != 0 {
		if err := paths.Ensure(); err != nil {
			return Info{}, err
		}
	}

	absBin, err := resolveExecutablePath(binPath)
	if err != nil {
		return Info{}, err
	}

	svcPath, err := ServiceFilePath(opts.System)
	if err != nil {
		return Info{}, err
	}
	if err := os.MkdirAll(filepath.Dir(svcPath), 0o755); err != nil {
		return Info{}, fmt.Errorf("创建自启配置目录失败：%w", err)
	}

	targetUser, targetHome := resolveTargetUserHome(opts)

	switch runtime.GOOS {
	case "darwin":
		label := macosLabelFor(opts.System)
		domain := fmt.Sprintf("gui/%d", os.Getuid())
		if opts.System {
			domain = "system"
		} else {
			// Clean up any legacy LaunchAgent sharing the system daemon label (io.hsprx.daemon)
			// so user tray auto-start never spawns a second LaunchAgent alongside io.hsprx.tray.
			_ = exec.Command("launchctl", "bootout", domain+"/"+MacOSSystemLabel).Run()
			if legacyPath, lerr := legacyMacOSUserServiceFilePath(); lerr == nil && legacyPath != svcPath {
				_ = exec.Command("launchctl", "unload", "-w", legacyPath).Run()
				_ = os.Remove(legacyPath)
			}
		}

		plist := buildMacOSPlist(absBin, paths, opts.Mode, opts.System, targetUser, targetHome)
		if err := os.WriteFile(svcPath, []byte(plist), 0o644); err != nil {
			return Info{}, fmt.Errorf("写入自启配置文件失败：%w", err)
		}
		if opts.System {
			_ = os.Chmod(svcPath, 0o644)
			_ = os.Chown(svcPath, 0, 0)
		}
		_ = exec.Command("launchctl", "bootout", domain+"/"+label).Run()
		if out, err := exec.Command("launchctl", "bootstrap", domain, svcPath).CombinedOutput(); err != nil {
			_ = exec.Command("launchctl", "unload", svcPath).Run()
			if out2, err2 := exec.Command("launchctl", "load", "-w", svcPath).CombinedOutput(); err2 != nil {
				return Info{}, fmt.Errorf("加载系统自启服务失败（%s；兼容模式：%v %s）",
					strings.TrimSpace(string(out)), err2, strings.TrimSpace(string(out2)))
			}
		} else {
			_ = exec.Command("launchctl", "enable", domain+"/"+label).Run()
		}
		return Status(opts.System)

	case "linux":
		if opts.Mode == "app" && !opts.System {
			if err := installLinuxDesktopAutostart(absBin); err != nil {
				return Info{}, err
			}
		}
		unit := buildLinuxSystemdUnit(absBin, paths, opts.System, targetUser, memoryMax)
		writeUnit := true
		if opts.System && packagedUnitMatches(unit) {
			// deb/rpm already ship this exact unit: don't shadow it with a copy in /etc (which would
			// keep future package updates of the unit from taking effect). An older copy generated
			// by `daemon install` (e.g. still pointing at /root/.config/hs-prx) is retired: disable
			// first so the enablement links are recreated for the vendor unit below.
			existing, rerr := os.ReadFile(svcPath)
			switch {
			case rerr != nil:
				writeUnit = false
			case string(existing) == unit || looksGeneratedUnit(existing):
				_, _ = systemctlRun("disable", linuxUnit)
				if err := os.Remove(svcPath); err != nil {
					if isReadOnlyFSErr(err) {
						return Info{}, errors.New(SandboxedSystemdHint)
					}
					return Info{}, fmt.Errorf("移除旧的 systemd 服务文件失败：%w", err)
				}
				writeUnit = false
			}
			// Otherwise a hand-written /etc unit exists: replace it with the generated one (as before).
		}
		if writeUnit {
			if err := os.WriteFile(svcPath, []byte(unit), 0o644); err != nil {
				if isReadOnlyFSErr(err) {
					return Info{}, errors.New(SandboxedSystemdHint)
				}
				return Info{}, fmt.Errorf("写入 systemd 服务文件失败：%w", err)
			}
		}
		if opts.System {
			if err := enableAndRestartLinuxUnit(true); err != nil {
				return Info{}, err
			}
			return Status(true)
		}

		// Enable linger FIRST so user manager is spawned and unattended reboots auto-start without login.
		if u, err := user.Current(); err == nil && u.Username != "" {
			_ = exec.Command("loginctl", "enable-linger", u.Username).Run()
		}
		if err := enableAndRestartLinuxUnit(false); err != nil {
			return Info{}, err
		}
		return Status(false)

	default:
		return Info{}, fmt.Errorf("当前操作系统 %s 不支持开机自启管理", runtime.GOOS)
	}
}

// enableAndRestartLinuxUnit reloads systemd, enables the unit for boot and then (re)starts it
// exactly once, so a unit that was already running picks up the new unit file and binary. Every
// step's failure is returned: the caller must never report a service as started when it is not.
func enableAndRestartLinuxUnit(system bool) error {
	var scope []string
	what, reloadWhat := "系统", ""
	if !system {
		scope = []string{"--user"}
		what, reloadWhat = "用户", "用户"
	}
	run := func(args ...string) ([]byte, error) {
		return systemctlRun(append(append([]string(nil), scope...), args...)...)
	}
	if out, err := run("daemon-reload"); err != nil {
		return fmt.Errorf("重载%s systemd 失败：%w（%s）", reloadWhat, err, strings.TrimSpace(string(out)))
	}
	if out, err := run("enable", linuxUnit); err != nil {
		return fmt.Errorf("启用%s自启服务失败：%w（%s）", what, err, strings.TrimSpace(string(out)))
	}
	// restart also starts a stopped unit; `enable --now` followed by restart would start it twice.
	if out, err := run("restart", linuxUnit); err != nil {
		return fmt.Errorf("启动%s自启服务失败：%w（%s）", what, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func resolveTargetUserHome(opts InstallOptions) (string, string) {
	targetUser := strings.TrimSpace(opts.User)
	if targetUser != "" {
		if u, err := user.Lookup(targetUser); err == nil && u.HomeDir != "" {
			return u.Username, u.HomeDir
		}
	}
	if u, err := user.Current(); err == nil {
		if targetUser == "" && u.Username != "root" {
			targetUser = u.Username
		}
		if u.HomeDir != "" {
			return targetUser, u.HomeDir
		}
	}
	home, _ := os.UserHomeDir()
	return targetUser, home
}

func Uninstall(system bool) (Info, error) {
	if runtime.GOOS == "windows" {
		return uninstallWindows(system)
	}
	svcPath, err := ServiceFilePath(system)
	if err != nil {
		return Info{}, err
	}
	switch runtime.GOOS {
	case "darwin":
		label := macosLabelFor(system)
		domain := fmt.Sprintf("gui/%d", os.Getuid())
		if system {
			domain = "system"
		}
		_ = exec.Command("launchctl", "bootout", domain+"/"+label).Run()
		_ = exec.Command("launchctl", "unload", "-w", svcPath).Run()
		if err := os.Remove(svcPath); err != nil && !os.IsNotExist(err) {
			return Info{}, fmt.Errorf("删除自启配置文件失败：%w", err)
		}
		if !system {
			// Also clean up any legacy user LaunchAgent plist using io.hsprx.daemon.
			_ = exec.Command("launchctl", "bootout", domain+"/"+MacOSSystemLabel).Run()
			if legacyPath, lerr := legacyMacOSUserServiceFilePath(); lerr == nil && legacyPath != svcPath {
				_ = exec.Command("launchctl", "unload", "-w", legacyPath).Run()
				if err := os.Remove(legacyPath); err != nil && !os.IsNotExist(err) {
					return Info{}, fmt.Errorf("删除旧版自启配置文件失败：%w", err)
				}
			}
		}
	case "linux":
		if system {
			if SystemdUnitDirReadOnly() {
				return Info{}, errors.New(SandboxedSystemdHint)
			}
			_ = exec.Command("systemctl", "disable", "--now", linuxUnit).Run()
			if err := os.Remove(svcPath); err != nil && !os.IsNotExist(err) {
				return Info{}, fmt.Errorf("删除系统服务文件失败：%w", err)
			}
			_ = exec.Command("systemctl", "daemon-reload").Run()
		} else {
			_ = exec.Command("systemctl", "--user", "disable", "--now", linuxUnit).Run()
			if err := os.Remove(svcPath); err != nil && !os.IsNotExist(err) {
				return Info{}, fmt.Errorf("删除用户服务文件失败：%w", err)
			}
			_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
			_ = removeLinuxDesktopAutostart()
		}
	}
	return Status(system)
}

// CombinedStatus inspects both system-wide and user-level auto-start registrations and returns
// a unified, human-readable Chinese status summary for the UI and API.
func CombinedStatus() (Info, error) {
	sysInfo, sysErr := Status(true)
	usrInfo, usrErr := Status(false)
	if sysErr != nil && usrErr != nil {
		return Info{}, usrErr
	}

	out := Info{
		Platform:        runtime.GOOS,
		ServiceAccount:  sysInfo.ServiceAccount,
		SystemInstalled: sysInfo.Installed,
		SystemRunning:   sysInfo.Running,
		SystemFile:      sysInfo.ServiceFile,
		UserInstalled:   usrInfo.Installed,
		UserRunning:     usrInfo.Running,
		UserFile:        usrInfo.ServiceFile,
		LingerEnabled:   usrInfo.LingerEnabled,
	}

	switch {
	case sysInfo.Installed && usrInfo.Installed:
		out.Scope = "both"
		out.Installed = true
		out.Running = sysInfo.Running || usrInfo.Running
		out.Mode = "system+" + usrInfo.Mode
		out.ServiceFile = sysInfo.ServiceFile
		out.PID = sysInfo.PID
		if out.PID == 0 {
			out.PID = usrInfo.PID
		}
		out.RebootReady = sysInfo.RebootReady || usrInfo.RebootReady
		out.Detail = "系统级开机后台自启 + 登录后托盘自启均已开启（单实例协同运行，仅显示一个状态栏图标）"
		if sysInfo.Warning != "" {
			out.Warning = sysInfo.Warning
		} else if usrInfo.Warning != "" {
			out.Warning = usrInfo.Warning
		}
	case sysInfo.Installed:
		out.Scope = "system"
		out.Installed = true
		out.Running = sysInfo.Running
		out.Mode = sysInfo.Mode
		out.ServiceFile = sysInfo.ServiceFile
		out.PID = sysInfo.PID
		out.RebootReady = sysInfo.RebootReady
		out.Warning = sysInfo.Warning
		if sysInfo.Running && sysInfo.PID > 0 {
			out.Detail = fmt.Sprintf("系统级开机后台自启运行中（PID %d），重启后无需登录即自动启动", sysInfo.PID)
		} else if sysInfo.Running {
			out.Detail = "系统级开机后台自启运行中，重启后无需登录即自动启动"
		} else {
			out.Detail = "系统级开机后台自启已配置，系统重启后无需登录即自动运行"
		}
	case usrInfo.Installed:
		out.Scope = "user"
		out.Installed = true
		out.Running = usrInfo.Running
		out.Mode = usrInfo.Mode
		out.ServiceFile = usrInfo.ServiceFile
		out.PID = usrInfo.PID
		out.RebootReady = usrInfo.RebootReady
		out.Warning = usrInfo.Warning
		if usrInfo.Mode == "app" {
			if runtime.GOOS == "windows" {
				out.Detail = "登录后自动启动并驻留任务栏托盘"
			} else {
				out.Detail = "登录后自动启动并驻留顶部菜单栏"
			}
		} else if usrInfo.Running {
			out.Detail = fmt.Sprintf("登录后台自启运行中（PID %d）", usrInfo.PID)
		} else {
			out.Detail = "登录后自动启动后台代理服务"
		}
	default:
		out.Scope = ""
		out.Installed = false
		out.Running = false
		out.ServiceFile = sysInfo.ServiceFile
		if out.ServiceFile == "" {
			out.ServiceFile = usrInfo.ServiceFile
		}
		out.Detail = "未开启开机自动启动"
	}
	return out, nil
}

func Status(system bool) (Info, error) {
	if runtime.GOOS == "windows" {
		return statusWindows(system)
	}
	svcPath, err := ServiceFilePath(system)
	if err != nil {
		return Info{}, err
	}
	vendorUnit := false
	if system && runtime.GOOS == "linux" {
		// deb/rpm installs ship the unit in the vendor directory instead of /etc/systemd/system.
		if _, statErr := os.Stat(svcPath); statErr != nil {
			for _, p := range packagedSystemUnitPaths {
				if _, err := os.Stat(p); err == nil {
					svcPath = p
					vendorUnit = true
					break
				}
			}
		}
	}
	info := Info{
		Platform:    runtime.GOOS,
		ServiceFile: svcPath,
	}
	if system {
		info.Scope = "system"
		info.SystemFile = svcPath
	} else {
		info.Scope = "user"
		info.UserFile = svcPath
	}

	activeLabel := macosLabelFor(system)
	if data, err := os.ReadFile(svcPath); err == nil {
		info.Installed = true
		if bytes.Contains(data, []byte("--minimized")) {
			info.Mode = "app"
		} else {
			info.Mode = "serve"
		}
		if system {
			info.SystemInstalled = true
		} else {
			info.UserInstalled = true
		}
	} else if runtime.GOOS == "darwin" && !system {
		// Detect legacy user LaunchAgent plist (io.hsprx.daemon.plist) for seamless upgrade/uninstall.
		if legacyPath, lerr := legacyMacOSUserServiceFilePath(); lerr == nil {
			if ldata, lreadErr := os.ReadFile(legacyPath); lreadErr == nil {
				info.Installed = true
				info.UserInstalled = true
				info.ServiceFile = legacyPath
				info.UserFile = legacyPath
				activeLabel = MacOSSystemLabel
				if bytes.Contains(ldata, []byte("--minimized")) {
					info.Mode = "app"
				} else {
					info.Mode = "serve"
				}
			}
		}
	}

	switch runtime.GOOS {
	case "darwin":
		domain := fmt.Sprintf("gui/%d/%s", os.Getuid(), activeLabel)
		if system {
			domain = "system/" + activeLabel
		}
		if out, err := exec.Command("launchctl", "print", domain).CombinedOutput(); err == nil {
			text := string(out)
			info.Running, info.PID = parseLaunchctlPrint(text)
			if info.Running {
				info.Detail = fmt.Sprintf("运行中（PID %d）", info.PID)
			} else {
				info.Detail = "已加载（待机就绪）"
			}
			info.RebootReady = info.Installed
		} else if !system {
			if out2, err2 := exec.Command("launchctl", "list", activeLabel).CombinedOutput(); err2 == nil {
				info.Running, info.PID = parseLaunchctlList(string(out2))
				info.Detail = "已加载"
				info.RebootReady = info.Installed
			} else if info.Installed {
				info.Warning = "已找到用户自启配置文件但尚未加载，请重新点击开启自启"
			}
		} else if info.Installed {
			info.Warning = "已找到系统级自启配置文件但尚未加载，请重新点击「开机后台自启」完成授权加载"
		}
		if system {
			info.SystemRunning = info.Running
		} else {
			info.UserRunning = info.Running
		}

	case "linux":
		args := []string{"is-active", linuxUnit}
		enArgs := []string{"is-enabled", linuxUnit}
		if !system {
			args = append([]string{"--user"}, args...)
			enArgs = append([]string{"--user"}, enArgs...)
		}
		out, err := exec.Command("systemctl", args...).CombinedOutput()
		text := strings.TrimSpace(string(out))
		if err == nil && text == "active" {
			info.Running = true
			info.Detail = "运行中"
		} else if info.Installed {
			info.Detail = "已停止"
		}
		enOut, enErr := exec.Command("systemctl", enArgs...).CombinedOutput()
		enabled := enErr == nil && strings.TrimSpace(string(enOut)) == "enabled"

		if system {
			if vendorUnit {
				// The packaged unit file always exists; auto-start is "installed" once it is enabled.
				info.Installed = enabled
				info.SystemInstalled = enabled
				if !enabled && !info.Running {
					info.Detail = ""
				}
			}
			info.SystemRunning = info.Running
			info.RebootReady = info.Installed && enabled
			if info.Installed && !enabled {
				info.Warning = "系统服务已安装但未启用，请重新点击「开机后台自启」"
			}
		} else {
			info.UserRunning = info.Running
			linger := checkLinuxLinger()
			info.LingerEnabled = &linger
			info.RebootReady = info.Installed && enabled && linger
			if info.Installed && !enabled {
				info.Warning = "用户服务已安装但未启用，请重新点击开启自启"
			}
		}
	}
	return info, nil
}

func buildMacOSPlist(absBin string, paths config.Paths, mode string, system bool, targetUser, targetHome string) string {
	label := macosLabelFor(system)
	progArgs := fmt.Sprintf("    <string>%s</string>\n    <string>serve</string>\n    <string>--daemon</string>", xmlEscape(absBin))
	if mode == "app" && !system {
		progArgs = fmt.Sprintf("    <string>%s</string>\n    <string>app</string>\n    <string>--minimized</string>", xmlEscape(absBin))
	}
	home := strings.TrimSpace(targetHome)
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	launchdLog := filepath.Join(paths.DataDir, "launchd.log")
	stdPath := "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"

	userBlock := ""
	if system && targetUser != "" && targetUser != "root" {
		userBlock = fmt.Sprintf("  <key>UserName</key>\n  <string>%s</string>\n", xmlEscape(targetUser))
	}
	abandonBlock := ""
	if mode == "app" && !system {
		// Allow detached self-update relaunch helpers spawned by the tray GUI to outlive LaunchAgent exit.
		abandonBlock = "  <key>AbandonProcessGroup</key>\n  <true/>\n"
	}

	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
%s  <key>ProgramArguments</key>
  <array>
%s
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>HOME</key>
    <string>%s</string>
    <key>PATH</key>
    <string>%s</string>
    <key>HS_PRX_CONFIG_DIR</key>
    <string>%s</string>
    <key>HS_PRX_DATA_DIR</key>
    <string>%s</string>
  </dict>
  <key>WorkingDirectory</key>
  <string>%s</string>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <dict>
    <key>SuccessfulExit</key>
    <false/>
  </dict>
%s  <key>ThrottleInterval</key>
  <integer>5</integer>
  <key>StandardOutPath</key>
  <string>%s</string>
  <key>StandardErrorPath</key>
  <string>%s</string>
</dict>
</plist>
`, label, userBlock, progArgs, xmlEscape(home), xmlEscape(stdPath),
		xmlEscape(paths.ConfigDir), xmlEscape(paths.DataDir), xmlEscape(paths.DataDir),
		abandonBlock, xmlEscape(launchdLog), xmlEscape(launchdLog))
}

// LinuxSystemUnit renders the systemd unit that `daemon install` would write (used by
// `hs-prx daemon unit`). The packaged hs-prx.service is exactly
// LinuxSystemUnit("/usr/bin/hs-prx", config.SystemPaths(), true, "", "").
func LinuxSystemUnit(absBin string, paths config.Paths, system bool, targetUser, memoryMax string) (string, error) {
	mm, err := NormalizeMemoryMax(memoryMax)
	if err != nil {
		return "", err
	}
	if targetUser != "" && !reSafeUsername.MatchString(targetUser) {
		return "", fmt.Errorf("无效的系统用户名 %q", targetUser)
	}
	return buildLinuxSystemdUnit(absBin, paths, system, targetUser, mm), nil
}

func buildLinuxSystemdUnit(absBin string, paths config.Paths, system bool, targetUser, memoryMax string) string {
	afterLine := "After=network-online.target\nWants=network-online.target"
	wantedBy := "multi-user.target"
	userLine := ""
	if !system {
		// Never use After=default.target alongside WantedBy=default.target (systemd ordering cycle!).
		afterLine = "After=network.target"
		wantedBy = "default.target"
	} else if targetUser != "" && targetUser != "root" {
		userLine = fmt.Sprintf("User=%s\n", targetUser)
	}
	var extra strings.Builder
	if memoryMax != "" {
		fmt.Fprintf(&extra, "MemoryMax=%s\n", memoryMax)
	}
	if system && userLine == "" && config.IsSystemPaths(paths) {
		extra.WriteString(linuxSystemHardening(absBin, paths))
	}
	return fmt.Sprintf(`[Unit]
Description=HS-PRX AnyTLS 代理网关
%s
StartLimitIntervalSec=60
StartLimitBurst=10

[Service]
Type=simple
%sWorkingDirectory=%s
Environment="PATH=/usr/local/bin:/usr/bin:/bin"
Environment="HS_PRX_CONFIG_DIR=%s"
Environment="HS_PRX_DATA_DIR=%s"
ExecStart="%s" serve --daemon
Restart=always
RestartSec=3
%s
[Install]
WantedBy=%s
`, afterLine, userLine, systemdEscape(paths.DataDir), systemdEscape(paths.ConfigDir), systemdEscape(paths.DataDir), systemdEscape(absBin), extra.String(), wantedBy)
}

// linuxSystemHardening returns the sandboxing directives used by the root service on the fixed
// system layout (/etc/hs-prx + /var/lib/hs-prx). Only directives that cannot affect proxying are
// used: the core still listens on any port, dials out freely and updates itself inside the data
// directory. Legacy migration and package installation run outside this sandbox (postinstall /
// terminal), which is why the service itself never needs to write /root or /usr.
//
// Home directories are read-only rather than hidden: a migrated root service may still point
// updates.core_binary_path at a file below /root or /home and must keep running it. Deeper
// ReadWritePaths= entries (a self-installed binary below a home dir) override the read-only
// mount, and StateDirectory=/the config dir live outside the protected trees.
func linuxSystemHardening(absBin string, paths config.Paths) string {
	var b strings.Builder
	b.WriteString("# 安全加固：服务只写配置目录与数据目录；旧目录迁移与系统包升级在沙箱外（安装脚本 / 终端）完成\n")
	if paths.DataDir == "/var/lib/hs-prx" {
		// systemd (re)creates /var/lib/hs-prx (0700) before setting up the sandbox and keeps it writable.
		b.WriteString("StateDirectory=hs-prx\nStateDirectoryMode=0700\n")
	}
	b.WriteString("NoNewPrivileges=yes\n")
	b.WriteString("ProtectSystem=strict\n")
	// "-": a missing config dir (created by the package / daemon install) must not abort the
	// namespace setup with an opaque 226/NAMESPACE; the service then reports the real error.
	b.WriteString("ReadWritePaths=" + systemdPathWord("-"+paths.ConfigDir) + " " + systemdPathWord(paths.DataDir) + "\n")
	if extra := selfUpdateWritablePaths(absBin); len(extra) > 0 {
		// Script/tarball installs replace their own binary (and sibling core/rules) on in-app
		// upgrade; "-" ignores directories that do not exist.
		words := make([]string, 0, len(extra))
		for _, p := range extra {
			words = append(words, systemdPathWord("-"+p))
		}
		b.WriteString("ReadWritePaths=" + strings.Join(words, " ") + "\n")
	}
	b.WriteString("ProtectHome=read-only\n")
	b.WriteString("PrivateTmp=yes\n")
	b.WriteString("ProtectKernelTunables=yes\n")
	b.WriteString("ProtectKernelModules=yes\n")
	b.WriteString("ProtectKernelLogs=yes\n")
	b.WriteString("ProtectControlGroups=yes\n")
	b.WriteString("RestrictSUIDSGID=yes\n")
	b.WriteString("RestrictRealtime=yes\n")
	b.WriteString("RestrictNamespaces=yes\n")
	b.WriteString("LockPersonality=yes\n")
	b.WriteString("SystemCallArchitectures=native\n")
	b.WriteString("RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK\n")
	return b.String()
}

// selfUpdateWritablePaths lists the install locations an in-app upgrade rewrites for binaries that
// are not managed by deb/rpm (the packaged /usr/bin/hs-prx is upgraded by the package manager).
func selfUpdateWritablePaths(absBin string) []string {
	if absBin == "" || filepath.Clean(absBin) == PackagedBinaryPath {
		return nil
	}
	binDir := filepath.Dir(filepath.Clean(absBin))
	prefix := filepath.Dir(binDir)
	return []string{
		binDir,
		filepath.Join(prefix, "lib", "hs-prx"),
		filepath.Join(prefix, "share", "hs-prx"),
	}
}

// systemdPathWord quotes a path for space-separated path lists (ReadWritePaths=).
func systemdPathWord(p string) string {
	esc := systemdEscape(p)
	if strings.ContainsAny(p, " \t") {
		return `"` + esc + `"`
	}
	return esc
}

var reMemoryMax = regexp.MustCompile(`^(?:[0-9]+(?:\.[0-9]+)?[KMGT]?|[0-9]{1,3}(?:\.[0-9]+)?%|infinity)$`)

// NormalizeMemoryMax validates a systemd MemoryMax= value ("512M", "1G", "80%", "infinity").
// Lower-case unit suffixes are accepted and upper-cased. Empty means "no limit configured".
func NormalizeMemoryMax(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil
	}
	if strings.EqualFold(v, "infinity") {
		return "infinity", nil
	}
	if n := len(v); n > 0 && strings.ContainsRune("kmgt", rune(v[n-1])) {
		v = v[:n-1] + strings.ToUpper(v[n-1:])
	}
	if !reMemoryMax.MatchString(v) {
		return "", fmt.Errorf("无效的内存上限 %q（示例：512M、1G、80%%）", raw)
	}
	return v, nil
}

// looksGeneratedUnit recognises a unit written by `hs-prx daemon install` (any version).
func looksGeneratedUnit(data []byte) bool {
	text := string(data)
	return strings.Contains(text, "Description=HS-PRX") &&
		strings.Contains(text, "serve --daemon") &&
		strings.Contains(text, `Environment="HS_PRX_CONFIG_DIR=`)
}

// packagedUnitMatches reports whether a deb/rpm vendor unit with exactly this content exists.
func packagedUnitMatches(unit string) bool {
	for _, p := range packagedSystemUnitPaths {
		if data, err := os.ReadFile(p); err == nil && string(data) == unit {
			return true
		}
	}
	return false
}

func systemdEscape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, `%`, `%%`)
	return s
}

func installLinuxDesktopAutostart(absBin string) error {
	cfgHome := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
	if cfgHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		cfgHome = filepath.Join(home, ".config")
	}
	dir := filepath.Join(cfgHome, "autostart")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	iconName := "network-transmit-receive"
	if _, err := os.Stat("/usr/share/icons/hicolor/scalable/apps/hs-prx.svg"); err == nil {
		iconName = "hs-prx"
	}
	entry := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=HS-PRX
Comment=AnyTLS 代理网关
Exec="%s" app --minimized
Icon=%s
Terminal=false
X-GNOME-Autostart-enabled=true
`, strings.ReplaceAll(absBin, `"`, `\"`), iconName)
	return os.WriteFile(filepath.Join(dir, "hs-prx.desktop"), []byte(entry), 0o644)
}

func removeLinuxDesktopAutostart() error {
	cfgHome := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
	if cfgHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		cfgHome = filepath.Join(home, ".config")
	}
	err := os.Remove(filepath.Join(cfgHome, "autostart", "hs-prx.desktop"))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func checkLinuxLinger() bool {
	u, err := user.Current()
	if err != nil || u.Username == "" {
		return false
	}
	out, err := exec.Command("loginctl", "show-user", u.Username, "-p", "Linger").Output()
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(out)), "linger=yes")
}

var (
	reLaunchdPID   = regexp.MustCompile(`(?m)^\s*pid\s*=\s*(\d+)`)
	reLaunchdState = regexp.MustCompile(`(?m)^\s*state\s*=\s*(\S+)`)
	reListPID      = regexp.MustCompile(`"PID"\s*=\s*(\d+)`)
)

func parseLaunchctlPrint(out string) (running bool, pid int) {
	if m := reLaunchdPID.FindStringSubmatch(out); len(m) == 2 {
		if v, err := strconv.Atoi(m[1]); err == nil && v > 0 {
			pid = v
			running = true
		}
	}
	if m := reLaunchdState.FindStringSubmatch(out); len(m) == 2 && m[1] == "running" {
		running = true
	}
	return running, pid
}

func parseLaunchctlList(out string) (running bool, pid int) {
	if m := reListPID.FindStringSubmatch(out); len(m) == 2 {
		if v, err := strconv.Atoi(m[1]); err == nil && v > 0 {
			return true, v
		}
	}
	return false, 0
}

// TailLogs reads only the bounded trailing window (up to 256 KiB) of the log file.
func TailLogs(paths config.Paths, lines int) (string, error) {
	f, err := os.Open(paths.LogFile)
	if err != nil {
		return "", err
	}
	defer f.Close()

	const maxTailBytes int64 = 256 << 10
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	offset := int64(0)
	if info.Size() > maxTailBytes {
		offset = info.Size() - maxTailBytes
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return "", err
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	if lines <= 0 {
		lines = 100
	}
	all := bytes.Split(bytes.TrimRight(data, "\n"), []byte("\n"))
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return string(bytes.Join(all, []byte("\n"))), nil
}

func xmlEscape(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	)
	return r.Replace(s)
}

package daemon

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

const (
	WindowsServiceName           = "HS-PRX"
	WindowsServiceDisplayName    = "HS-PRX AnyTLS 代理网关"
	WindowsServiceDescription    = "HS-PRX AnyTLS 代理网关后台系统服务，开机无需登录即可自动运行并支持故障自动恢复。"
	WindowsServiceVirtualAccount = `NT SERVICE\HS-PRX`
	WindowsServiceLocalSystem    = "LocalSystem"
	WindowsRunRegKey             = `Software\Microsoft\Windows\CurrentVersion\Run`
	WindowsRunRegValue           = "HS-PRX"
	WindowsRunDisplayPath        = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run\HS-PRX`
	WindowsSCMDisplayPath        = `SCM:HS-PRX`

	WindowsPowerEventSleep = 1
	WindowsPowerEventWake  = 2
)

var (
	// ErrServiceRestartRequested may be returned by the RunWindowsService callback so SCM
	// treats the exit as a non-zero restart signal (paired with FailureActionsOnNonCrashFailures).
	ErrServiceRestartRequested = errors.New("windows service restart requested")
	// ErrNotServiceProcess indicates StartServiceCtrlDispatcherW was called outside SCM.
	ErrNotServiceProcess = errors.New("--service-run 仅可由 Windows 服务控制管理器（SCM）启动，前台运行请使用 hs-prx serve")
)

// QuoteWindowsArg quotes a single argument using Windows CommandLineToArgvW rules so paths
// with spaces (e.g. C:\Program Files\HS-PRX\hs-prx.exe) are immune to Unquoted Service Path
// and argument injection hazards.
func QuoteWindowsArg(arg string) string {
	if arg == "" {
		return `""`
	}
	needsQuote := strings.ContainsAny(arg, " \t\n\v\"")
	if !needsQuote {
		return arg
	}
	var b strings.Builder
	b.Grow(len(arg) + 4)
	b.WriteByte('"')
	backslashes := 0
	for i := 0; i < len(arg); i++ {
		ch := arg[i]
		if ch == '\\' {
			backslashes++
			continue
		}
		if ch == '"' {
			// Escape all preceding backslashes + the quote itself.
			for j := 0; j < backslashes*2+1; j++ {
				b.WriteByte('\\')
			}
			b.WriteByte('"')
			backslashes = 0
			continue
		}
		for j := 0; j < backslashes; j++ {
			b.WriteByte('\\')
		}
		backslashes = 0
		b.WriteByte(ch)
	}
	// Trailing backslashes before the closing quote must be doubled.
	for j := 0; j < backslashes*2; j++ {
		b.WriteByte('\\')
	}
	b.WriteByte('"')
	return b.String()
}

// BuildWindowsCommandLine joins argv with proper Windows quoting.
func BuildWindowsCommandLine(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = QuoteWindowsArg(a)
	}
	return strings.Join(quoted, " ")
}

// SelectWindowsServiceAccount chooses the service logon account.
// Default uses least-privilege virtual service account NT SERVICE\HS-PRX;
// Wintun TUN driver mode requires LocalSystem so sing-box can load wintun and manage routes.
func SelectWindowsServiceAccount(enableTUN bool) (startName string, displayLabel string) {
	if enableTUN {
		return "", WindowsServiceLocalSystem
	}
	return WindowsServiceVirtualAccount, WindowsServiceVirtualAccount
}

// BuildWindowsServiceCommand constructs the quoted SCM binary command line.
// Always binds to --scope system and --service-run; never injects user profile paths.
func BuildWindowsServiceCommand(svcBin string) string {
	// Always quote the executable path even if it has no spaces, per Microsoft SCM hardening guidance.
	cleanBin := strings.TrimSpace(svcBin)
	quotedBin := QuoteWindowsArg(cleanBin)
	if !strings.HasPrefix(quotedBin, `"`) {
		quotedBin = `"` + quotedBin + `"`
	}
	return quotedBin + " --scope system serve --service-run"
}

// BuildWindowsUserRunCommand constructs the HKCU Run registry value command line.
func BuildWindowsUserRunCommand(exePath, mode string) string {
	cleanBin := strings.TrimSpace(exePath)
	quotedBin := QuoteWindowsArg(cleanBin)
	if !strings.HasPrefix(quotedBin, `"`) {
		quotedBin = `"` + quotedBin + `"`
	}
	if mode == "app" {
		return quotedBin + " app --minimized"
	}
	return quotedBin + " serve --daemon"
}

// ValidateWindowsServiceInstallPath enforces the security boundary for Windows System Services:
//   - must be hs-prx.exe (never the GUI subsystem HS-PRX-Desktop.exe),
//   - must NOT reside in a directory writable by standard/non-admin users (prevents local privilege escalation).
func ValidateWindowsServiceInstallPath(svcBin string, dirWritableByNonAdmins bool) error {
	clean := strings.TrimSpace(svcBin)
	if clean == "" {
		return errors.New("无法确定 Windows 系统服务可执行文件路径")
	}
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(clean, `\`, "/")))
	if base == "hs-prx-desktop.exe" {
		return errors.New("Windows 系统服务必须注册控制台服务程序 hs-prx.exe，不能直接注册桌面程序 HS-PRX-Desktop.exe")
	}
	if !strings.HasSuffix(base, ".exe") {
		return fmt.Errorf("无效的 Windows 服务程序：%s", clean)
	}
	if dirWritableByNonAdmins {
		return fmt.Errorf("安全拒绝：程序所在目录（%s）允许普通用户写入，禁止注册为高权限 Windows 系统服务或对其提权；"+
			"请使用机器级安装包（HS-PRX-*-machine-setup.exe）安装到受管理员保护的 Program Files 目录后再开启系统服务",
			filepath.Dir(clean))
	}
	return nil
}

// IsWindowsServiceAccountLocalSystem checks whether an SCM ServiceStartName denotes LocalSystem.
func IsWindowsServiceAccountLocalSystem(startName string) bool {
	s := strings.ToLower(strings.TrimSpace(startName))
	return s == "" || s == "localsystem" || s == `.\localsystem` || s == `nt authority\system`
}

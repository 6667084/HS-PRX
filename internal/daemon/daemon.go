package daemon

import (
	"bytes"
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
	macosLabel = "io.hsprx.daemon"
	linuxUnit  = "hs-prx.service"
)

type InstallOptions struct {
	Mode   string // "serve" (default) | "app" (desktop tray minimized on login)
	System bool   // Linux only: install system-wide /etc/systemd/system/hs-prx.service (requires root)
}

type Info struct {
	Platform      string `json:"platform"`
	Mode          string `json:"mode,omitempty"`
	ServiceFile   string `json:"service_file"`
	Installed     bool   `json:"installed"`
	Running       bool   `json:"running"`
	PID           int    `json:"pid,omitempty"`
	LingerEnabled *bool  `json:"linger_enabled,omitempty"`
	RebootReady   bool   `json:"reboot_ready"`
	Warning       string `json:"warning,omitempty"`
	Detail        string `json:"detail,omitempty"`
}

func ServiceFilePath(system bool) (string, error) {
	switch runtime.GOOS {
	case "darwin":
		if system {
			return filepath.Join("/Library/LaunchDaemons", macosLabel+".plist"), nil
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "Library", "LaunchAgents", macosLabel+".plist"), nil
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
		return "", fmt.Errorf("daemon management unsupported on %s", runtime.GOOS)
	}
}

func Install(binPath string, paths config.Paths, opts InstallOptions) (Info, error) {
	if err := paths.Ensure(); err != nil {
		return Info{}, err
	}
	if opts.Mode == "" {
		opts.Mode = "serve"
	}
	if opts.Mode != "serve" && opts.Mode != "app" {
		return Info{}, fmt.Errorf("invalid daemon mode %q (use serve|app)", opts.Mode)
	}

	absBin, err := filepath.Abs(binPath)
	if err != nil {
		return Info{}, err
	}
	if resolved, err := filepath.EvalSymlinks(absBin); err == nil && resolved != "" {
		absBin = resolved
	}

	svcPath, err := ServiceFilePath(opts.System)
	if err != nil {
		return Info{}, err
	}
	if err := os.MkdirAll(filepath.Dir(svcPath), 0o755); err != nil {
		return Info{}, err
	}

	switch runtime.GOOS {
	case "darwin":
		plist := buildMacOSPlist(absBin, paths, opts.Mode)
		if err := os.WriteFile(svcPath, []byte(plist), 0o644); err != nil {
			return Info{}, err
		}
		domain := fmt.Sprintf("gui/%d", os.Getuid())
		if opts.System {
			domain = "system"
		}
		_ = exec.Command("launchctl", "bootout", domain+"/"+macosLabel).Run()
		if out, err := exec.Command("launchctl", "bootstrap", domain, svcPath).CombinedOutput(); err != nil {
			_ = exec.Command("launchctl", "unload", svcPath).Run()
			if out2, err2 := exec.Command("launchctl", "load", "-w", svcPath).CombinedOutput(); err2 != nil {
				return Info{}, fmt.Errorf("launchctl bootstrap failed (%s); legacy load failed: %w (%s)",
					strings.TrimSpace(string(out)), err2, strings.TrimSpace(string(out2)))
			}
		} else {
			_ = exec.Command("launchctl", "enable", domain+"/"+macosLabel).Run()
		}
		return Status(opts.System)

	case "linux":
		if opts.Mode == "app" && !opts.System {
			if err := installLinuxDesktopAutostart(absBin); err != nil {
				return Info{}, err
			}
		}
		unit := buildLinuxSystemdUnit(absBin, paths, opts.System)
		if err := os.WriteFile(svcPath, []byte(unit), 0o644); err != nil {
			return Info{}, err
		}
		if opts.System {
			if out, err := exec.Command("systemctl", "daemon-reload").CombinedOutput(); err != nil {
				return Info{}, fmt.Errorf("systemctl daemon-reload: %w (%s)", err, strings.TrimSpace(string(out)))
			}
			if out, err := exec.Command("systemctl", "enable", "--now", linuxUnit).CombinedOutput(); err != nil {
				return Info{}, fmt.Errorf("systemctl enable --now: %w (%s)", err, strings.TrimSpace(string(out)))
			}
			_ = exec.Command("systemctl", "restart", linuxUnit).Run()
			return Status(true)
		}

		// Enable linger FIRST so user manager is spawned and unattended reboots auto-start without login.
		if u, err := user.Current(); err == nil && u.Username != "" {
			_ = exec.Command("loginctl", "enable-linger", u.Username).Run()
		}
		if out, err := exec.Command("systemctl", "--user", "daemon-reload").CombinedOutput(); err != nil {
			return Info{}, fmt.Errorf("systemctl --user daemon-reload: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		if out, err := exec.Command("systemctl", "--user", "enable", "--now", linuxUnit).CombinedOutput(); err != nil {
			return Info{}, fmt.Errorf("systemctl --user enable --now: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		_ = exec.Command("systemctl", "--user", "restart", linuxUnit).Run()
		return Status(false)

	default:
		return Info{}, fmt.Errorf("unsupported OS %s", runtime.GOOS)
	}
}

func Uninstall(system bool) (Info, error) {
	svcPath, err := ServiceFilePath(system)
	if err != nil {
		return Info{}, err
	}
	switch runtime.GOOS {
	case "darwin":
		domain := fmt.Sprintf("gui/%d", os.Getuid())
		if system {
			domain = "system"
		}
		_ = exec.Command("launchctl", "bootout", domain+"/"+macosLabel).Run()
		_ = exec.Command("launchctl", "unload", "-w", svcPath).Run()
		if err := os.Remove(svcPath); err != nil && !os.IsNotExist(err) {
			return Info{}, err
		}
	case "linux":
		if system {
			_ = exec.Command("systemctl", "disable", "--now", linuxUnit).Run()
			if err := os.Remove(svcPath); err != nil && !os.IsNotExist(err) {
				return Info{}, err
			}
			_ = exec.Command("systemctl", "daemon-reload").Run()
		} else {
			_ = exec.Command("systemctl", "--user", "disable", "--now", linuxUnit).Run()
			if err := os.Remove(svcPath); err != nil && !os.IsNotExist(err) {
				return Info{}, err
			}
			_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
			_ = removeLinuxDesktopAutostart()
		}
	}
	return Status(system)
}

func Status(system bool) (Info, error) {
	svcPath, err := ServiceFilePath(system)
	if err != nil {
		return Info{}, err
	}
	info := Info{
		Platform:    runtime.GOOS,
		ServiceFile: svcPath,
	}
	if data, err := os.ReadFile(svcPath); err == nil {
		info.Installed = true
		if bytes.Contains(data, []byte("--minimized")) {
			info.Mode = "app"
		} else {
			info.Mode = "serve"
		}
	}

	switch runtime.GOOS {
	case "darwin":
		domain := fmt.Sprintf("gui/%d/%s", os.Getuid(), macosLabel)
		if system {
			domain = "system/" + macosLabel
		}
		if out, err := exec.Command("launchctl", "print", domain).CombinedOutput(); err == nil {
			text := string(out)
			info.Running, info.PID = parseLaunchctlPrint(text)
			if info.Running {
				info.Detail = fmt.Sprintf("running (pid %d)", info.PID)
			} else {
				info.Detail = "loaded (not running)"
			}
			if system {
				info.RebootReady = info.Installed
			} else {
				info.RebootReady = info.Installed
				info.Warning = "LaunchAgent starts automatically at user login; for pre-login unattended boot use `sudo hs-prx daemon install --system`"
			}
		} else if out2, err2 := exec.Command("launchctl", "list", macosLabel).CombinedOutput(); err2 == nil {
			info.Running, info.PID = parseLaunchctlList(string(out2))
			info.Detail = strings.TrimSpace(string(out2))
			info.RebootReady = info.Installed && !system
		} else if info.Installed && !system {
			info.Warning = "LaunchAgent plist exists but is not loaded into launchd; run `hs-prx daemon install`"
		} else if info.Installed && system {
			info.Warning = "LaunchDaemon plist exists but is not loaded into system domain; run `sudo hs-prx daemon install --system`"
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
		info.Detail = text
		if err == nil && text == "active" {
			info.Running = true
		}
		enOut, enErr := exec.Command("systemctl", enArgs...).CombinedOutput()
		enabled := enErr == nil && strings.TrimSpace(string(enOut)) == "enabled"

		if system {
			info.RebootReady = info.Installed && enabled
		} else {
			linger := checkLinuxLinger()
			info.LingerEnabled = &linger
			info.RebootReady = info.Installed && enabled && linger
			if info.Installed && !linger {
				info.Warning = "systemd linger is disabled; run `sudo loginctl enable-linger $USER` or `sudo hs-prx daemon install --system` for unattended reboot auto-start"
			} else if info.Installed && !enabled {
				info.Warning = "systemd unit is installed but disabled; run `hs-prx daemon install` to re-enable"
			}
		}
	}
	return info, nil
}

func buildMacOSPlist(absBin string, paths config.Paths, mode string) string {
	progArgs := fmt.Sprintf("    <string>%s</string>\n    <string>serve</string>", xmlEscape(absBin))
	if mode == "app" {
		progArgs = fmt.Sprintf("    <string>%s</string>\n    <string>app</string>\n    <string>--minimized</string>", xmlEscape(absBin))
	}
	home, _ := os.UserHomeDir()
	launchdLog := filepath.Join(paths.DataDir, "launchd.log")
	stdPath := "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"

	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
  <key>ProgramArguments</key>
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
  <key>ThrottleInterval</key>
  <integer>5</integer>
  <key>StandardOutPath</key>
  <string>%s</string>
  <key>StandardErrorPath</key>
  <string>%s</string>
</dict>
</plist>
`, macosLabel, progArgs, xmlEscape(home), xmlEscape(stdPath),
		xmlEscape(paths.ConfigDir), xmlEscape(paths.DataDir), xmlEscape(paths.DataDir),
		xmlEscape(launchdLog), xmlEscape(launchdLog))
}

func buildLinuxSystemdUnit(absBin string, paths config.Paths, system bool) string {
	afterLine := "After=network-online.target\nWants=network-online.target"
	wantedBy := "multi-user.target"
	if !system {
		// Never use After=default.target alongside WantedBy=default.target (systemd ordering cycle!).
		afterLine = "After=network.target"
		wantedBy = "default.target"
	}
	return fmt.Sprintf(`[Unit]
Description=HS-PRX AnyTLS Proxy Gateway
%s
StartLimitIntervalSec=60
StartLimitBurst=10

[Service]
Type=simple
WorkingDirectory=%s
Environment="PATH=/usr/local/bin:/usr/bin:/bin"
Environment="HS_PRX_CONFIG_DIR=%s"
Environment="HS_PRX_DATA_DIR=%s"
ExecStart="%s" serve
Restart=always
RestartSec=3

[Install]
WantedBy=%s
`, afterLine, systemdEscape(paths.DataDir), systemdEscape(paths.ConfigDir), systemdEscape(paths.DataDir), systemdEscape(absBin), wantedBy)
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
Comment=AnyTLS Proxy Gateway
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

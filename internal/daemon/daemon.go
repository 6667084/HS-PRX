package daemon

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/6667084/HS-PRX/internal/config"
)

const (
	macosLabel  = "io.hsprx.daemon"
	linuxUnit   = "hs-prx.service"
)

type Info struct {
	Platform    string `json:"platform"`
	ServiceFile string `json:"service_file"`
	Installed   bool   `json:"installed"`
	Running     bool   `json:"running"`
	Detail      string `json:"detail,omitempty"`
}

func ServiceFilePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "LaunchAgents", macosLabel+".plist"), nil
	case "linux":
		return filepath.Join(home, ".config", "systemd", "user", linuxUnit), nil
	default:
		return "", fmt.Errorf("daemon management unsupported on %s", runtime.GOOS)
	}
}

func Install(binPath string, paths config.Paths) (Info, error) {
	if err := paths.Ensure(); err != nil {
		return Info{}, err
	}
	svcPath, err := ServiceFilePath()
	if err != nil {
		return Info{}, err
	}
	if err := os.MkdirAll(filepath.Dir(svcPath), 0o755); err != nil {
		return Info{}, err
	}
	absBin, err := filepath.Abs(binPath)
	if err != nil {
		return Info{}, err
	}

	switch runtime.GOOS {
	case "darwin":
		plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>serve</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>StandardOutPath</key>
  <string>%s</string>
  <key>StandardErrorPath</key>
  <string>%s</string>
</dict>
</plist>
`, macosLabel, xmlEscape(absBin), xmlEscape(paths.LogFile), xmlEscape(paths.LogFile))
		if err := os.WriteFile(svcPath, []byte(plist), 0o644); err != nil {
			return Info{}, err
		}
		_ = exec.Command("launchctl", "unload", svcPath).Run()
		if out, err := exec.Command("launchctl", "load", "-w", svcPath).CombinedOutput(); err != nil {
			return Info{}, fmt.Errorf("launchctl load: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return Status()

	case "linux":
		unit := fmt.Sprintf(`[Unit]
Description=HS-PRX AnyTLS Proxy Gateway
After=network-online.target

[Service]
Type=simple
ExecStart=%s serve
Restart=on-failure
RestartSec=3

[Install]
WantedBy=default.target
`, absBin)
		if err := os.WriteFile(svcPath, []byte(unit), 0o644); err != nil {
			return Info{}, err
		}
		_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
		if out, err := exec.Command("systemctl", "--user", "enable", "--now", linuxUnit).CombinedOutput(); err != nil {
			return Info{}, fmt.Errorf("systemctl enable --now: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return Status()
	default:
		return Info{}, fmt.Errorf("unsupported OS %s", runtime.GOOS)
	}
}

func Uninstall() (Info, error) {
	svcPath, err := ServiceFilePath()
	if err != nil {
		return Info{}, err
	}
	switch runtime.GOOS {
	case "darwin":
		_ = exec.Command("launchctl", "unload", "-w", svcPath).Run()
		_ = os.Remove(svcPath)
	case "linux":
		_ = exec.Command("systemctl", "--user", "disable", "--now", linuxUnit).Run()
		_ = os.Remove(svcPath)
		_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
	}
	return Status()
}

func Status() (Info, error) {
	svcPath, err := ServiceFilePath()
	if err != nil {
		return Info{}, err
	}
	info := Info{
		Platform:    runtime.GOOS,
		ServiceFile: svcPath,
	}
	if _, err := os.Stat(svcPath); err == nil {
		info.Installed = true
	}

	switch runtime.GOOS {
	case "darwin":
		out, err := exec.Command("launchctl", "list", macosLabel).CombinedOutput()
		if err == nil {
			info.Running = true
			info.Detail = strings.TrimSpace(string(out))
		}
	case "linux":
		out, err := exec.Command("systemctl", "--user", "is-active", linuxUnit).CombinedOutput()
		text := strings.TrimSpace(string(out))
		info.Detail = text
		if err == nil && text == "active" {
			info.Running = true
		}
	}
	return info, nil
}

func TailLogs(paths config.Paths, lines int) (string, error) {
	data, err := os.ReadFile(paths.LogFile)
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

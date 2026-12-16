package updater

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// InstallMeta is placed next to HS-PRX binaries on Windows by installers/packagers so the app
// reliably identifies its installation kind without heuristics.
type InstallMeta struct {
	InstallKind string `json:"install_kind"` // "user_installer" | "machine_installer" | "portable" | "headless"
	Scope       string `json:"scope"`        // "user" | "system"
	Arch        string `json:"arch"`         // "amd64" | "arm64"
	AppID       string `json:"app_id,omitempty"`
}

func ReadInstallMeta(exeDir string) (InstallMeta, bool) {
	if strings.TrimSpace(exeDir) == "" {
		return InstallMeta{}, false
	}
	data, err := os.ReadFile(filepath.Join(exeDir, "install-meta.json"))
	if err != nil {
		return InstallMeta{}, false
	}
	var meta InstallMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return InstallMeta{}, false
	}
	return meta, true
}

func detectWindowsInstallKind() InstallKind {
	exe, err := installKindExecutable()
	if err != nil || strings.TrimSpace(exe) == "" {
		return InstallWinPortable
	}
	dir := filepath.Dir(exe)
	if meta, ok := ReadInstallMeta(dir); ok {
		switch strings.ToLower(strings.TrimSpace(meta.InstallKind)) {
		case "user_installer", "win-user-installer":
			return InstallWinUserInstaller
		case "machine_installer", "win-machine-installer":
			return InstallWinMachineInstaller
		case "portable", "headless", "win-portable":
			return InstallWinPortable
		}
	}
	// Fallback without install-meta.json: treat Program Files paths as machine-level to forbid
	// unprivileged self-overwrite or unsafe elevation.
	cleanLower := strings.ToLower(filepath.Clean(dir))
	for _, envName := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432"} {
		if pf := strings.TrimSpace(installKindGetenv(envName)); pf != "" {
			pfLower := strings.ToLower(filepath.Clean(pf))
			if cleanLower == pfLower || strings.HasPrefix(cleanLower, pfLower+`\`) || strings.HasPrefix(cleanLower, pfLower+"/") {
				return InstallWinMachineInstaller
			}
		}
	}
	return InstallWinPortable
}

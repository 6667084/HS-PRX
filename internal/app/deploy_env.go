package app

import (
	"io"
	"os"
	"runtime"
	"strings"
)

const (
	DeployEnvMacOSDesktop    = "macos_desktop"
	DeployEnvLinuxDesktop    = "linux_desktop"
	DeployEnvWindowsDesktop  = "windows_desktop"
	DeployEnvWindowsService  = "windows_service"
	DeployEnvWindowsHeadless = "windows_headless"
	DeployEnvDocker          = "docker"
	DeployEnvLinuxHeadless   = "linux_headless"
	DeployEnvMacOSHeadless   = "macos_headless"
	DeployEnvOther           = "other"
)

// DeployInfo summarizes the detected installation / runtime environment so UI, CLI,
// and HTTP prompt pages can tailor navigation and upgrade instructions accurately.
type DeployInfo struct {
	Env           string `json:"env"`
	Label         string `json:"label"`
	RuntimeMode   string `json:"runtime_mode"` // desktop | headless | service
	InContainer   bool   `json:"in_container"`
	IsDesktopApp  bool   `json:"is_desktop_app"`
	InAppUpgrade  bool   `json:"in_app_upgrade"`
	WebUpdateHint bool   `json:"web_update_hint"`
}

// DetectDeployInfo inspects the current OS, build mode, executable bundle path,
// container markers, and optional HS_PRX_DEPLOY_ENV override.
func DetectDeployInfo() DeployInfo {
	exePath, _ := os.Executable()
	return detectDeployInfoWith(
		runtime.GOOS,
		BuildMode,
		exePath,
		detectRunningInContainer(),
		os.Getenv("HS_PRX_DEPLOY_ENV"),
	)
}

func detectDeployInfoWith(goos, buildMode, exePath string, inContainer bool, envOverride string) DeployInfo {
	override := normalizeDeployEnvOverride(envOverride)
	if override != "" {
		return buildDeployInfo(override)
	}
	if inContainer {
		return buildDeployInfo(DeployEnvDocker)
	}

	mode := strings.ToLower(strings.TrimSpace(buildMode))
	lowExe := strings.ToLower(strings.TrimSpace(exePath))
	switch strings.ToLower(strings.TrimSpace(goos)) {
	case "darwin":
		if mode == "desktop" || strings.Contains(lowExe, ".app/contents/macos/") {
			return buildDeployInfo(DeployEnvMacOSDesktop)
		}
		return buildDeployInfo(DeployEnvMacOSHeadless)
	case "linux":
		if mode == "desktop" {
			return buildDeployInfo(DeployEnvLinuxDesktop)
		}
		return buildDeployInfo(DeployEnvLinuxHeadless)
	case "windows":
		if mode == "service" {
			return buildDeployInfo(DeployEnvWindowsService)
		}
		if mode == "desktop" || strings.HasSuffix(lowExe, "hs-prx-desktop.exe") {
			return buildDeployInfo(DeployEnvWindowsDesktop)
		}
		return buildDeployInfo(DeployEnvWindowsHeadless)
	default:
		return buildDeployInfo(DeployEnvOther)
	}
}

func normalizeDeployEnvOverride(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "docker", "container", "podman", "k8s", "kubernetes":
		return DeployEnvDocker
	case "macos_desktop", "darwin_desktop":
		return DeployEnvMacOSDesktop
	case "linux_desktop":
		return DeployEnvLinuxDesktop
	case "windows_desktop", "win_desktop":
		return DeployEnvWindowsDesktop
	case "windows_service", "win_service":
		return DeployEnvWindowsService
	case "windows_headless", "win_headless":
		return DeployEnvWindowsHeadless
	case "linux_headless", "headless":
		return DeployEnvLinuxHeadless
	case "macos_headless", "darwin_headless":
		return DeployEnvMacOSHeadless
	case "other":
		return DeployEnvOther
	default:
		return ""
	}
}

func buildDeployInfo(env string) DeployInfo {
	switch env {
	case DeployEnvMacOSDesktop:
		return DeployInfo{
			Env:           DeployEnvMacOSDesktop,
			Label:         "macOS 桌面版",
			RuntimeMode:   "desktop",
			InContainer:   false,
			IsDesktopApp:  true,
			InAppUpgrade:  true,
			WebUpdateHint: false,
		}
	case DeployEnvLinuxDesktop:
		return DeployInfo{
			Env:           DeployEnvLinuxDesktop,
			Label:         "Linux 桌面版",
			RuntimeMode:   "desktop",
			InContainer:   false,
			IsDesktopApp:  true,
			InAppUpgrade:  true,
			WebUpdateHint: false,
		}
	case DeployEnvWindowsDesktop:
		return DeployInfo{
			Env:           DeployEnvWindowsDesktop,
			Label:         "Windows 桌面版",
			RuntimeMode:   "desktop",
			InContainer:   false,
			IsDesktopApp:  true,
			InAppUpgrade:  true,
			WebUpdateHint: false,
		}
	case DeployEnvWindowsService:
		return DeployInfo{
			Env:           DeployEnvWindowsService,
			Label:         "Windows 系统服务",
			RuntimeMode:   "service",
			InContainer:   false,
			IsDesktopApp:  false,
			InAppUpgrade:  false,
			WebUpdateHint: true,
		}
	case DeployEnvWindowsHeadless:
		return DeployInfo{
			Env:           DeployEnvWindowsHeadless,
			Label:         "Windows 命令行版",
			RuntimeMode:   "headless",
			InContainer:   false,
			IsDesktopApp:  false,
			InAppUpgrade:  true,
			WebUpdateHint: true,
		}
	case DeployEnvDocker:
		return DeployInfo{
			Env:           DeployEnvDocker,
			Label:         "Docker / 容器部署",
			RuntimeMode:   "headless",
			InContainer:   true,
			IsDesktopApp:  false,
			InAppUpgrade:  false,
			WebUpdateHint: true,
		}
	case DeployEnvLinuxHeadless:
		return DeployInfo{
			Env:           DeployEnvLinuxHeadless,
			Label:         "Linux 无头服务器版",
			RuntimeMode:   "headless",
			InContainer:   false,
			IsDesktopApp:  false,
			InAppUpgrade:  true,
			WebUpdateHint: true,
		}
	case DeployEnvMacOSHeadless:
		return DeployInfo{
			Env:           DeployEnvMacOSHeadless,
			Label:         "macOS 命令行服务版",
			RuntimeMode:   "headless",
			InContainer:   false,
			IsDesktopApp:  false,
			InAppUpgrade:  true,
			WebUpdateHint: true,
		}
	default:
		return DeployInfo{
			Env:           DeployEnvOther,
			Label:         "通用部署版",
			RuntimeMode:   "headless",
			InContainer:   false,
			IsDesktopApp:  false,
			InAppUpgrade:  false,
			WebUpdateHint: true,
		}
	}
}

func detectRunningInContainer() bool {
	if strings.TrimSpace(os.Getenv("KUBERNETES_SERVICE_HOST")) != "" ||
		strings.TrimSpace(os.Getenv("DOCKER_CONTAINER")) != "" ||
		strings.TrimSpace(os.Getenv("container")) != "" {
		return true
	}
	for _, marker := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(marker); err == nil {
			return true
		}
	}
	if runtime.GOOS == "linux" {
		if f, err := os.Open("/proc/1/cgroup"); err == nil {
			raw, _ := io.ReadAll(io.LimitReader(f, 16<<10))
			_ = f.Close()
			if cgroupLooksContainerized(string(raw)) {
				return true
			}
		}
	}
	return false
}

func cgroupLooksContainerized(content string) bool {
	low := strings.ToLower(content)
	for _, tok := range []string{"docker", "containerd", "kubepods", "podman", "libpod", "crio", "/lxc/"} {
		if strings.Contains(low, tok) {
			return true
		}
	}
	return false
}

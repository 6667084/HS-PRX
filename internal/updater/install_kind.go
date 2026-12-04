package updater

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// InstallKind describes how the running HS-PRX was installed, which decides how it is upgraded.
type InstallKind string

const (
	// InstallSelf covers tarball / install.sh installs and the macOS app: in-app upgrade replaces
	// the files in place.
	InstallSelf InstallKind = "self"
	// InstallDeb / InstallRPM: /usr/bin/hs-prx is owned by dpkg / rpm; upgrades go through the
	// package manager so its database stays the single source of truth.
	InstallDeb InstallKind = "deb"
	InstallRPM InstallKind = "rpm"
	// InstallContainer (HS_PRX_CONTAINER=1): the application is part of the image; only the core and
	// rule-sets (data volume) are updated in place.
	InstallContainer InstallKind = "container"
)

// App update modes exposed as State.AppUpdateMode.
const (
	AppUpdateModeSelf      = "self"
	AppUpdateModePackage   = "package"
	AppUpdateModeContainer = "container"
)

// PackagedExecutable is where the deb/rpm packages install hs-prx.
const PackagedExecutable = "/usr/bin/hs-prx"

// PackageUpdateCommand is the terminal command that upgrades a deb/rpm installation.
const PackageUpdateCommand = "sudo hs-prx update app"

// IsPackage reports whether the installation is managed by dpkg or rpm.
func (k InstallKind) IsPackage() bool { return k == InstallDeb || k == InstallRPM }

// UpdateMode maps the installation kind to "self" | "package" | "container".
func (k InstallKind) UpdateMode() string {
	switch {
	case k.IsPackage():
		return AppUpdateModePackage
	case k == InstallContainer:
		return AppUpdateModeContainer
	default:
		return AppUpdateModeSelf
	}
}

// UpdateHint is the one-line Chinese instruction shown instead of the in-app upgrade button
// (empty for self-upgradable installations).
func (k InstallKind) UpdateHint() string {
	switch {
	case k.IsPackage():
		return "当前通过系统包安装，请在服务器终端执行：" + PackageUpdateCommand
	case k == InstallContainer:
		return "当前为容器部署，应用不能在容器内自升级，请更换为新版本镜像后重建容器（内核与规则集仍可在线更新）"
	default:
		return ""
	}
}

// Detection hooks (tests inject fakes; production code never reassigns them).
var (
	installKindGOOS       = runtime.GOOS
	installKindGetenv     = os.Getenv
	installKindExecutable = os.Executable
	installKindLookPath   = exec.LookPath
	installKindRun        = func(name string, args ...string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, name, args...).Run()
	}

	installKindOnce   sync.Once
	installKindCached InstallKind
)

// DetectInstallKind returns the (cached) installation kind of the running process.
func DetectInstallKind() InstallKind {
	installKindOnce.Do(func() { installKindCached = detectInstallKind() })
	return installKindCached
}

func detectInstallKind() InstallKind {
	switch strings.ToLower(strings.TrimSpace(installKindGetenv("HS_PRX_CONTAINER"))) {
	case "1", "true", "yes", "on":
		return InstallContainer
	}
	// The explicit deployment override understood by the Web UI (internal/app/deploy_env.go) also
	// marks a container. Marker files (/.dockerenv …) are deliberately not used: a deb/rpm installed
	// inside a long-lived container is still upgraded by its package manager.
	switch strings.ToLower(strings.TrimSpace(installKindGetenv("HS_PRX_DEPLOY_ENV"))) {
	case "docker", "container", "podman", "k8s", "kubernetes":
		return InstallContainer
	}
	if installKindGOOS != "linux" {
		return InstallSelf
	}
	exe, err := installKindExecutable()
	if err != nil || strings.TrimSpace(exe) == "" {
		return InstallSelf
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		exe = resolved
	}
	if filepath.Clean(exe) != PackagedExecutable {
		return InstallSelf
	}
	if _, err := installKindLookPath("dpkg-query"); err == nil && installKindRun("dpkg-query", "-S", PackagedExecutable) == nil {
		return InstallDeb
	}
	if _, err := installKindLookPath("rpm"); err == nil && installKindRun("rpm", "-qf", PackagedExecutable) == nil {
		return InstallRPM
	}
	return InstallSelf
}

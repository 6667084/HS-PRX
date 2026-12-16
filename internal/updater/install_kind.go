package updater

import (
	"context"
	"errors"
	"fmt"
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
	// InstallPackageUnverified: the binary is /usr/bin/hs-prx but the dpkg/rpm ownership query
	// failed (database locked or broken, command crashed or timed out), so it is unknown whether a
	// package manager owns the file. In-place replacement is refused; detection is retried later.
	InstallPackageUnverified InstallKind = "package-unverified"
	// Windows installation kinds determined via sibling install-meta.json or install path.
	InstallWinUserInstaller    InstallKind = "win-user-installer"
	InstallWinMachineInstaller InstallKind = "win-machine-installer"
	InstallWinPortable         InstallKind = "win-portable"
)

// App update modes exposed as State.AppUpdateMode.
const (
	AppUpdateModeSelf      = "self"
	AppUpdateModeInstaller = "installer"
	AppUpdateModePackage   = "package"
	AppUpdateModeContainer = "container"
)

// PackagedExecutable is where the deb/rpm packages install hs-prx.
const PackagedExecutable = "/usr/bin/hs-prx"

// PackageUpdateCommand is the terminal command that upgrades a deb/rpm installation.
const PackageUpdateCommand = "sudo hs-prx update app"

// IsPackage reports whether the installation is managed by an OS package / machine installer.
func (k InstallKind) IsPackage() bool {
	return k == InstallDeb || k == InstallRPM || k == InstallWinMachineInstaller
}

// UpdateMode maps the installation kind to "self" | "installer" | "package" | "container".
func (k InstallKind) UpdateMode() string {
	switch {
	case k == InstallWinUserInstaller:
		return AppUpdateModeInstaller
	case k.IsPackage() || k == InstallPackageUnverified:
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
	case k == InstallWinMachineInstaller:
		return "当前为 Windows 机器级 / 系统服务安装，请以管理员身份运行新版 HS-PRX-*-machine-setup.exe 或在管理员终端执行：hs-prx --scope system update app"
	case k.IsPackage():
		return "当前通过系统包安装，请在服务器终端执行：" + PackageUpdateCommand
	case k == InstallContainer:
		return "当前为容器部署，应用不能在容器内自升级，请更换为新版本镜像后重建容器（内核与规则集仍可在线更新）"
	case k == InstallPackageUnverified:
		return "无法确认 " + PackagedExecutable + " 是否由系统包（dpkg / rpm）管理（包数据库查询失败），" +
			"为避免覆盖包管理的文件已暂停应用内升级；请稍后重试，或在服务器终端执行：" + PackageUpdateCommand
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
	// installKindRun runs an ownership query in the C locale (the "not owned" messages are matched
	// literally) and returns its combined output.
	installKindRun = func(name string, args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C", "LANGUAGE=")
		return cmd.CombinedOutput()
	}
	installKindNow = time.Now

	installKindMu      sync.Mutex
	installKindCached  InstallKind
	installKindDetail  string
	installKindChecked time.Time
)

// installKindRetryInterval throttles re-detection while the result is InstallPackageUnverified.
const installKindRetryInterval = 30 * time.Second

// DetectInstallKind returns the installation kind of the running process. Definite results are
// cached for the life of the process; InstallPackageUnverified is re-checked (at most every
// installKindRetryInterval) so a transient package-database failure does not stick.
func DetectInstallKind() InstallKind {
	installKindMu.Lock()
	defer installKindMu.Unlock()
	if installKindCached != "" &&
		(installKindCached != InstallPackageUnverified || installKindNow().Sub(installKindChecked) < installKindRetryInterval) {
		return installKindCached
	}
	installKindCached, installKindDetail = detectInstallKind()
	installKindChecked = installKindNow()
	return installKindCached
}

// InstallKindDetail explains an InstallPackageUnverified result (the failed queries); "" otherwise.
func InstallKindDetail() string {
	installKindMu.Lock()
	defer installKindMu.Unlock()
	return installKindDetail
}

func detectInstallKind() (InstallKind, string) {
	switch strings.ToLower(strings.TrimSpace(installKindGetenv("HS_PRX_CONTAINER"))) {
	case "1", "true", "yes", "on":
		return InstallContainer, ""
	}
	// The explicit deployment override understood by the Web UI (internal/app/deploy_env.go) also
	// marks a container. Marker files (/.dockerenv …) are deliberately not used: a deb/rpm installed
	// inside a long-lived container is still upgraded by its package manager.
	switch strings.ToLower(strings.TrimSpace(installKindGetenv("HS_PRX_DEPLOY_ENV"))) {
	case "docker", "container", "podman", "k8s", "kubernetes":
		return InstallContainer, ""
	}
	if installKindGOOS == "windows" {
		return detectWindowsInstallKind(), ""
	}
	if installKindGOOS != "linux" {
		return InstallSelf, ""
	}
	exe, err := installKindExecutable()
	if err != nil || strings.TrimSpace(exe) == "" {
		return InstallSelf, ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		exe = resolved
	}
	if filepath.ToSlash(filepath.Clean(exe)) != PackagedExecutable {
		return InstallSelf, ""
	}
	// /usr/bin is the package location: only a query that positively answers "not owned" (or a
	// missing package tool) lets the file be replaced in place. Any other failure is "unverified".
	dpkg, dpkgDetail := queryOwnership("dpkg-query", "no path found matching pattern", "-S", PackagedExecutable)
	if dpkg == ownershipOwned {
		return InstallDeb, ""
	}
	rpm, rpmDetail := queryOwnership("rpm", "is not owned by any package", "-qf", PackagedExecutable)
	if rpm == ownershipOwned {
		return InstallRPM, ""
	}
	if dpkg == ownershipUnknown || rpm == ownershipUnknown {
		var details []string
		for _, d := range []string{dpkgDetail, rpmDetail} {
			if d != "" {
				details = append(details, d)
			}
		}
		return InstallPackageUnverified, strings.Join(details, "；")
	}
	return InstallSelf, ""
}

type ownership int

const (
	ownershipNotOwned ownership = iota // tool absent, or it confirmed that no package owns the file
	ownershipOwned
	ownershipUnknown // the query itself failed
)

// queryOwnership runs a package-ownership query. Exit status 1 together with the tool's literal
// "not owned" message (dpkg-query: "no path found matching pattern", rpm: "is not owned by any
// package") is the only accepted negative answer; locks, database errors, crashes and timeouts
// are reported as ownershipUnknown with a short detail.
func queryOwnership(tool, notOwnedMarker string, args ...string) (ownership, string) {
	if _, err := installKindLookPath(tool); err != nil {
		return ownershipNotOwned, ""
	}
	out, err := installKindRun(tool, args...)
	if err == nil {
		return ownershipOwned, ""
	}
	text := strings.TrimSpace(string(out))
	var exitErr interface{ ExitCode() int }
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 && strings.Contains(text, notOwnedMarker) {
		return ownershipNotOwned, ""
	}
	detail := fmt.Sprintf("%s %s 执行失败：%v", tool, strings.Join(args, " "), err)
	if text != "" {
		detail += "（" + tailText(text, 200) + "）"
	}
	return ownershipUnknown, detail
}

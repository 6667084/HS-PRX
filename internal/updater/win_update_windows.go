//go:build windows

package updater

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/6667084/HS-PRX/internal/fileutil"
	"github.com/6667084/HS-PRX/internal/singbox"
)

var (
	modKernel32WinUpd           = syscall.NewLazyDLL("kernel32.dll")
	modAdvapi32WinUpd           = syscall.NewLazyDLL("advapi32.dll")
	procOpenProcessWinUpd       = modKernel32WinUpd.NewProc("OpenProcess")
	procGetExitCodeProcWinUpd   = modKernel32WinUpd.NewProc("GetExitCodeProcess")
	procWaitNamedPipeWWinUpd    = modKernel32WinUpd.NewProc("WaitNamedPipeW")
	procGetTokenInfoWinUpd      = modAdvapi32WinUpd.NewProc("GetTokenInformation")
	procOpenSCManagerWinUpd     = modAdvapi32WinUpd.NewProc("OpenSCManagerW")
	procOpenServiceWinUpd       = modAdvapi32WinUpd.NewProc("OpenServiceW")
	procStartServiceWinUpd      = modAdvapi32WinUpd.NewProc("StartServiceW")
	procControlServiceWinUpd    = modAdvapi32WinUpd.NewProc("ControlService")
	procQuerySvcStatusExWinUpd  = modAdvapi32WinUpd.NewProc("QueryServiceStatusEx")
	procCloseSvcHandleWinUpd    = modAdvapi32WinUpd.NewProc("CloseServiceHandle")
)

const (
	winUpdProcessQueryLimited = 0x1000
	winUpdStillActive         = 259
	winUpdTokenElevationClass = 20
	winUpdSCManagerConnect    = 0x0001
	winUpdServiceQueryStatus  = 0x0004
	winUpdServiceStart        = 0x0010
	winUpdServiceStop         = 0x0020
	winUpdServiceStopped      = 1
	winUpdServiceRunning      = 4
	winUpdControlStop         = 1
	winUpdErrServiceNotActive = syscall.Errno(1062)
	winUpdErrServiceRunning   = syscall.Errno(1056)
)

type winUpdTokenElevation struct {
	TokenIsElevated uint32
}

type winUpdServiceStatus struct {
	ServiceType             uint32
	CurrentState            uint32
	ControlsAccepted        uint32
	Win32ExitCode           uint32
	ServiceSpecificExitCode uint32
	CheckPoint              uint32
	WaitHint                uint32
}

type winUpdServiceStatusProcess struct {
	ServiceType             uint32
	CurrentState            uint32
	ControlsAccepted        uint32
	Win32ExitCode           uint32
	ServiceSpecificExitCode uint32
	CheckPoint              uint32
	WaitHint                uint32
	ProcessId               uint32
	ServiceFlags            uint32
}

func winUpdIsElevated() bool {
	tok, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return false
	}
	defer tok.Close()
	var elev winUpdTokenElevation
	var retLen uint32
	r1, _, _ := procGetTokenInfoWinUpd.Call(
		uintptr(tok),
		winUpdTokenElevationClass,
		uintptr(unsafe.Pointer(&elev)),
		unsafe.Sizeof(elev),
		uintptr(unsafe.Pointer(&retLen)),
	)
	return r1 != 0 && elev.TokenIsElevated != 0
}

func winUpdAcquireLock(runtimeDir string) (*os.File, error) {
	if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(runtimeDir, "app-update.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := fileutil.LockFile(f, true, true); err != nil {
		_ = f.Close()
		if errors.Is(err, fileutil.ErrWouldBlock) {
			return nil, errors.New("已有另一个 HS-PRX 升级任务正在进行，请稍候")
		}
		return nil, err
	}
	return f, nil
}

func winUpdCheckWritableDir(dir string) error {
	f, err := os.CreateTemp(dir, ".hs-prx-upd-probe-*")
	if err != nil {
		return fmt.Errorf("当前用户无权写入安装目录（%s），便携版升级禁止自动提权；请移至用户可写目录或改用安装包升级：%w", dir, err)
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return nil
}

func (m *Manager) updateAppWindows(ctx context.Context, kind InstallKind) (AppResult, error) {
	if kind != InstallWinUserInstaller && kind != InstallWinPortable && kind != InstallSelf && kind != "" {
		return AppResult{}, &AppUpdateUnsupportedError{Kind: kind}
	}
	if err := m.paths.Ensure(); err != nil {
		return AppResult{}, err
	}
	updLock, err := winUpdAcquireLock(m.paths.RuntimeDir)
	if err != nil {
		return AppResult{}, err
	}
	defer func() {
		_ = fileutil.UnlockFile(updLock)
		_ = updLock.Close()
	}()

	CleanupOldWindowsStaging(m.paths.DataDir, 10*time.Minute)

	m.mu.Lock()
	m.state.AppUpdating = true
	m.state.AppError = ""
	apiURL := m.appReleaseAPIURL
	curVer := m.appCurrentVersion
	buildMode := m.appBuildMode
	m.mu.Unlock()

	succeeded := false
	defer func() {
		m.mu.Lock()
		m.state.AppUpdating = false
		if succeeded {
			m.state.AppCheckedAt = time.Now()
			m.lastAppFail = time.Time{}
		} else {
			m.lastAppFail = time.Now()
		}
		m.mu.Unlock()
		m.saveState()
	}()

	fail := func(e error) (AppResult, error) {
		m.setAppErr(e)
		return AppResult{}, e
	}

	rel, err := m.fetchLatestRelease(ctx, apiURL)
	if err != nil {
		return fail(err)
	}
	latest := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	releaseURL := strings.TrimSpace(rel.HTMLURL)
	if releaseURL == "" {
		releaseURL = "https://github.com/6667084/HS-PRX/releases/tag/" + rel.TagName
	}
	m.mu.Lock()
	m.state.AppVersion = curVer
	m.state.AppLatest = latest
	m.state.AppReleaseURL = releaseURL
	m.mu.Unlock()

	if curVer != "" && singbox.CompareVersions(curVer, latest) >= 0 {
		m.mu.Lock()
		m.state.AppHasUpdate = false
		m.state.AppError = ""
		m.mu.Unlock()
		succeeded = true
		return AppResult{
			Updated:        false,
			CurrentVersion: curVer,
			Version:        curVer,
			Message:        fmt.Sprintf("当前已是最新版 HS-PRX v%s", curVer),
		}, nil
	}

	exe, err := os.Executable()
	if err != nil {
		return fail(fmt.Errorf("无法定位当前程序路径：%w", err))
	}
	installDir := filepath.Dir(exe)

	// Locate sibling hs-prx.exe to stage as external coordinator OUTSIDE installDir.
	coordinatorSrc := filepath.Join(installDir, "hs-prx.exe")
	if info, serr := os.Stat(coordinatorSrc); serr != nil || info.IsDir() {
		coordinatorSrc = exe
	}
	relaunchExe := exe
	if buildMode == "desktop" {
		if desk := filepath.Join(installDir, "HS-PRX-Desktop.exe"); func() bool {
			info, serr := os.Stat(desk)
			return serr == nil && !info.IsDir()
		}() {
			relaunchExe = desk
		}
	}

	stageBase := filepath.Join(m.paths.DataDir, "staging")
	if err := fileutil.MkdirAllPrivate(stageBase, 0o700); err != nil {
		return fail(fmt.Errorf("创建升级暂存目录失败：%w", err))
	}
	stageDir := filepath.Join(stageBase, fmt.Sprintf("app-update-%s-%d", latest, time.Now().UnixNano()))
	if err := fileutil.MkdirAllPrivate(stageDir, 0o700); err != nil {
		return fail(fmt.Errorf("创建升级任务目录失败：%w", err))
	}

	coordinatorExe := filepath.Join(stageDir, "hs-prx-updater.exe")
	if err := copyFileExact(coordinatorSrc, coordinatorExe, 0o755); err != nil {
		_ = os.RemoveAll(stageDir)
		return fail(fmt.Errorf("准备外部更新协调器失败：%w", err))
	}

	assetName, err := selectAppAssetName(latest, "windows", runtime.GOARCH, buildMode)
	if err != nil {
		_ = os.RemoveAll(stageDir)
		return fail(err)
	}
	assetBytes, err := m.downloadVerifiedWindowsAsset(ctx, rel, assetName, 220<<20)
	if err != nil {
		_ = os.RemoveAll(stageDir)
		return fail(err)
	}

	var coordArgs []string
	switch kind {
	case InstallWinUserInstaller:
		installerPath := filepath.Join(stageDir, assetName)
		if err := os.WriteFile(installerPath, assetBytes, 0o700); err != nil {
			_ = os.RemoveAll(stageDir)
			return fail(fmt.Errorf("写入安装包失败：%w", err))
		}
		coordArgs = []string{
			"__win-apply-update",
			"--mode", "installer",
			"--installer", installerPath,
			"--install-dir", installDir,
			"--data-dir", m.paths.DataDir,
			"--runtime-dir", m.paths.RuntimeDir,
			"--wait-pid", strconv.Itoa(os.Getpid()),
			"--relaunch", relaunchExe,
			"--target-version", latest,
		}
	default:
		// Portable / headless ZIP path: must be user-writable, NEVER elevate!
		if err := winUpdCheckWritableDir(installDir); err != nil {
			_ = os.RemoveAll(stageDir)
			return fail(err)
		}
		payloadDir := filepath.Join(stageDir, "payload")
		extracted, err := ExtractAllowlistedZip(assetBytes, WindowsPortableAllowlist(), payloadDir)
		if err != nil {
			_ = os.RemoveAll(stageDir)
			return fail(fmt.Errorf("解压并校验 Windows 更新压缩包失败：%w", err))
		}
		stagedCLI, ok := extracted["hs-prx.exe"]
		if !ok {
			_ = os.RemoveAll(stageDir)
			return fail(errors.New("更新压缩包缺少 hs-prx.exe"))
		}
		if err := verifyWindowsStagedCLI(ctx, stagedCLI, latest); err != nil {
			_ = os.RemoveAll(stageDir)
			return fail(err)
		}
		coordArgs = []string{
			"__win-apply-update",
			"--mode", "portable",
			"--stage", payloadDir,
			"--install-dir", installDir,
			"--data-dir", m.paths.DataDir,
			"--runtime-dir", m.paths.RuntimeDir,
			"--wait-pid", strconv.Itoa(os.Getpid()),
			"--relaunch", relaunchExe,
			"--target-version", latest,
		}
	}

	_ = WriteRelaunchMarker(m.paths.RuntimeDir, os.Getpid(), latest)
	coordPID, err := spawnDetachedWindowsCoordinator(coordinatorExe, coordArgs)
	if err != nil {
		_ = os.RemoveAll(stageDir)
		return fail(fmt.Errorf("启动外部更新协调器失败：%w", err))
	}

	m.mu.Lock()
	m.state.AppHasUpdate = false
	m.state.AppUpdatedAt = time.Now()
	m.state.AppError = ""
	m.mu.Unlock()
	succeeded = true
	m.saveState()

	return AppResult{
		Updated:        true,
		Accepted:       true,
		State:          "prepared",
		CurrentVersion: curVer,
		Version:        latest,
		TargetVersion:  latest,
		RestartPending: true,
		Restarting:     true,
		CoordinatorPID: coordPID,
		TargetKind:     "binary",
		TargetPath:     relaunchExe,
		Message:        fmt.Sprintf("HS-PRX v%s 更新包校验通过，已交由外部更新协调器静默安装并自动重启…", latest),
	}, nil
}

// updateAppMachineWindows upgrades a Program Files / Windows SCM Service installation from an elevated CLI.
func (m *Manager) updateAppMachineWindows(ctx context.Context) (AppResult, error) {
	if !winUpdIsElevated() {
		return AppResult{}, errors.New("当前为 Windows 机器级 / 系统服务安装，升级需要管理员权限，请在管理员终端执行：hs-prx --scope system update app")
	}
	if err := m.paths.Ensure(); err != nil {
		return AppResult{}, err
	}
	updLock, err := winUpdAcquireLock(m.paths.RuntimeDir)
	if err != nil {
		return AppResult{}, err
	}
	defer func() {
		_ = fileutil.UnlockFile(updLock)
		_ = updLock.Close()
	}()

	CleanupOldWindowsStaging(m.paths.DataDir, 10*time.Minute)

	m.mu.Lock()
	m.state.AppUpdating = true
	m.state.AppError = ""
	apiURL := m.appReleaseAPIURL
	curVer := m.appCurrentVersion
	m.mu.Unlock()

	succeeded := false
	defer func() {
		m.mu.Lock()
		m.state.AppUpdating = false
		if succeeded {
			m.state.AppCheckedAt = time.Now()
			m.lastAppFail = time.Time{}
		} else {
			m.lastAppFail = time.Now()
		}
		m.mu.Unlock()
		m.saveState()
	}()

	fail := func(e error) (AppResult, error) {
		m.setAppErr(e)
		return AppResult{}, e
	}

	rel, err := m.fetchLatestRelease(ctx, apiURL)
	if err != nil {
		return fail(err)
	}
	latest := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	if curVer != "" && singbox.CompareVersions(curVer, latest) >= 0 {
		succeeded = true
		return AppResult{
			Updated:        false,
			CurrentVersion: curVer,
			Version:        curVer,
			Message:        fmt.Sprintf("当前已是最新版 HS-PRX v%s", curVer),
		}, nil
	}

	assetName := fmt.Sprintf("HS-PRX-%s-windows-%s-machine-setup.exe", latest, runtime.GOARCH)
	assetBytes, err := m.downloadVerifiedWindowsAsset(ctx, rel, assetName, 220<<20)
	if err != nil {
		return fail(err)
	}

	exe, err := os.Executable()
	if err != nil {
		return fail(err)
	}
	installDir := filepath.Dir(exe)
	stageBase := filepath.Join(m.paths.DataDir, "staging")
	if err := fileutil.EnsureSystemPrivateDir(stageBase); err != nil {
		return fail(err)
	}
	stageDir := filepath.Join(stageBase, fmt.Sprintf("app-update-%s-%d", latest, time.Now().UnixNano()))
	if err := fileutil.EnsureSystemPrivateDir(stageDir); err != nil {
		return fail(err)
	}

	coordinatorExe := filepath.Join(stageDir, "hs-prx-updater.exe")
	if err := copyFileExact(exe, coordinatorExe, 0o755); err != nil {
		_ = os.RemoveAll(stageDir)
		return fail(err)
	}
	installerPath := filepath.Join(stageDir, assetName)
	if err := os.WriteFile(installerPath, assetBytes, 0o700); err != nil {
		_ = os.RemoveAll(stageDir)
		return fail(err)
	}

	coordArgs := []string{
		"__win-apply-update",
		"--mode", "machine",
		"--installer", installerPath,
		"--install-dir", installDir,
		"--data-dir", m.paths.DataDir,
		"--runtime-dir", m.paths.RuntimeDir,
		"--wait-pid", strconv.Itoa(os.Getpid()),
		"--target-version", latest,
	}
	coordPID, err := spawnDetachedWindowsCoordinator(coordinatorExe, coordArgs)
	if err != nil {
		_ = os.RemoveAll(stageDir)
		return fail(fmt.Errorf("启动机器级更新协调器失败：%w", err))
	}

	succeeded = true
	return AppResult{
		Updated:        true,
		Accepted:       true,
		State:          "prepared",
		CurrentVersion: curVer,
		Version:        latest,
		TargetVersion:  latest,
		RestartPending: true,
		Restarting:     true,
		CoordinatorPID: coordPID,
		Message:        fmt.Sprintf("已校验并交由外部协调器安装机器级安装包 v%s（升级期间自动暂停并恢复系统服务），进度日志位于 %s", latest, filepath.Join(m.paths.DataDir, "update-coordinator.log")),
	}, nil
}

func verifyWindowsStagedCLI(ctx context.Context, cliPath, expectedVer string) error {
	vCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(vCtx, cliPath, "version")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: winCreateNoWindow,
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("新版本 hs-prx.exe 预校验失败：%v（%s）", err, strings.TrimSpace(string(out)))
	}
	text := strings.TrimSpace(string(out))
	if expectedVer != "" && !strings.Contains(text, expectedVer) {
		return fmt.Errorf("新版本程序版本号不匹配：实得 %q，期望包含 %q", text, expectedVer)
	}
	return nil
}

func copyFileExact(src, dst string, mode os.FileMode) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, mode)
}

func spawnDetachedWindowsCoordinator(exePath string, args []string) (int, error) {
	cmd := exec.Command(exePath, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: winDetachedProcess | winCreateNewGroup | winCreateNoWindow,
	}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := 0
	if cmd.Process != nil {
		pid = cmd.Process.Pid
		_ = cmd.Process.Release()
	}
	return pid, nil
}

// RunWindowsUpdateCoordinator implements the hidden internal subcommand `__win-apply-update`
// executed from a staged copy outside the install directory so Windows file locks never block updates.
func RunWindowsUpdateCoordinator(args []string) error {
	fs := flag.NewFlagSet("__win-apply-update", flag.ContinueOnError)
	mode := fs.String("mode", "", "installer | portable | machine")
	installerPath := fs.String("installer", "", "verified installer exe path")
	stagePayload := fs.String("stage", "", "verified portable payload dir")
	installDir := fs.String("install-dir", "", "target install directory")
	dataDir := fs.String("data-dir", "", "HS-PRX data directory")
	runtimeDir := fs.String("runtime-dir", "", "HS-PRX runtime directory")
	waitPID := fs.Int("wait-pid", 0, "calling PID to wait for")
	relaunch := fs.String("relaunch", "", "executable to relaunch after update")
	targetVer := fs.String("target-version", "", "target version")
	if err := fs.Parse(args); err != nil {
		return err
	}

	logPath := filepath.Join(*dataDir, "update-coordinator.log")
	logLine := func(format string, a ...any) {
		if *dataDir == "" {
			return
		}
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return
		}
		defer f.Close()
		fmt.Fprintf(f, "[%s] %s\n", time.Now().Format(time.RFC3339), fmt.Sprintf(format, a...))
	}
	logLine("coordinator start mode=%s target=%s wait_pid=%d install_dir=%s", *mode, *targetVer, *waitPID, *installDir)

	// 1. Ask same-user desktop app (if any) to exit cleanly via Named Pipe.
	if *mode != "machine" && strings.TrimSpace(*runtimeDir) != "" {
		if err := sendSameUserQuitForUpdate(*runtimeDir); err == nil {
			logLine("sent quit-for-update to same-user desktop pipe")
		}
	}

	// 2. Wait patiently for the caller process to release locks and exit.
	if *waitPID > 0 {
		waitForWinPIDExit(*waitPID, 25*time.Second)
	}
	// Brief settle window for sing-box Job Object & file handles to close cleanly.
	time.Sleep(600 * time.Millisecond)

	var applyErr error
	switch *mode {
	case "installer":
		innoLog := filepath.Join(*dataDir, "inno-update.log")
		applyErr = runSilentInnoSetup(*installerPath, innoLog)
	case "portable":
		applyErr = ApplyPortableStagedDir(*stagePayload, *installDir)
	case "machine":
		wasRunning := winUpdIsServiceRunning("HS-PRX")
		if wasRunning {
			logLine("stopping Windows service HS-PRX before machine installer upgrade")
			if serr := winUpdStopService("HS-PRX", 15*time.Second); serr != nil {
				applyErr = fmt.Errorf("升级前停止 Windows 系统服务 HS-PRX 失败，已中止安装：%w", serr)
				break
			}
		}
		innoLog := filepath.Join(*dataDir, "inno-machine-update.log")
		applyErr = runSilentInnoSetup(*installerPath, innoLog)
		if applyErr != nil {
			if wasRunning {
				// Best-effort restore previous service state when installer fails.
				_ = winUpdStartService("HS-PRX", 15*time.Second)
			}
			break
		}
		if wasRunning {
			logLine("restarting Windows service HS-PRX after machine installer upgrade")
			if serr := winUpdStartService("HS-PRX", 15*time.Second); serr != nil {
				logLine("error: failed to restart HS-PRX service after upgrade: %v", serr)
				applyErr = fmt.Errorf("新版本安装包已完成安装，但重启 Windows 系统服务 HS-PRX 失败（请执行 sc start HS-PRX）：%w", serr)
			}
		}
	default:
		applyErr = fmt.Errorf("未知的更新模式：%q", *mode)
	}

	if applyErr != nil {
		logLine("update failed: %v", applyErr)
		return applyErr
	}
	logLine("update succeeded for version %s", *targetVer)

	// 3. Relaunch desktop app (if requested and non-machine mode).
	if *mode != "machine" && strings.TrimSpace(*relaunch) != "" {
		if info, err := os.Stat(*relaunch); err == nil && !info.IsDir() {
			var relaunchArgs []string
			if strings.EqualFold(filepath.Base(*relaunch), "HS-PRX-Desktop.exe") {
				relaunchArgs = []string{"app"}
			}
			cmd := exec.Command(*relaunch, relaunchArgs...)
			cmd.SysProcAttr = &syscall.SysProcAttr{
				CreationFlags: winDetachedProcess | winCreateNewGroup,
			}
			if err := cmd.Start(); err != nil {
				logLine("relaunch failed (%s): %v", *relaunch, err)
			} else {
				logLine("relaunched %s", *relaunch)
			}
		}
	}
	return nil
}

func runSilentInnoSetup(installerPath, logPath string) error {
	if strings.TrimSpace(installerPath) == "" {
		return errors.New("缺少安装包路径")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, installerPath, SilentInnoSetupArgs(logPath)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: winCreateNoWindow,
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 3010 {
			// 3010 = ERROR_SUCCESS_REBOOT_REQUIRED (files scheduled / installed cleanly)
			return nil
		}
		return fmt.Errorf("静默安装包执行失败：%v（%s）", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func waitForWinPIDExit(pid int, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !winUpdProcessAlive(pid) {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func winUpdProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	r1, _, e1 := procOpenProcessWinUpd.Call(winUpdProcessQueryLimited, 0, uintptr(uint32(pid)))
	if r1 == 0 {
		return e1 == winErrAccessDenied
	}
	h := syscall.Handle(r1)
	defer syscall.CloseHandle(h)
	var code uint32
	r2, _, _ := procGetExitCodeProcWinUpd.Call(uintptr(h), uintptr(unsafe.Pointer(&code)))
	return r2 != 0 && code == winUpdStillActive
}

// sendSameUserQuitForUpdate uses the canonical shared pipe path from fileutil.DesktopActivatePipeName
// and validates the desktop process's JSON acknowledgment.
func sendSameUserQuitForUpdate(runtimeDir string) error {
	pipeName := fileutil.DesktopActivatePipeName(runtimeDir)
	namePtr, err := syscall.UTF16PtrFromString(pipeName)
	if err != nil {
		return err
	}
	_, _, _ = procWaitNamedPipeWWinUpd.Call(uintptr(unsafe.Pointer(namePtr)), 1500)
	h, err := syscall.CreateFile(
		namePtr,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		0,
		nil,
		syscall.OPEN_EXISTING,
		0,
		0,
	)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)
	msg := []byte("quit-for-update\n")
	var written uint32
	if err := syscall.WriteFile(h, msg, &written, nil); err != nil {
		return err
	}
	buf := make([]byte, 256)
	var read uint32
	if err := syscall.ReadFile(h, buf, &read, nil); err != nil || read == 0 {
		return errors.New("未收到桌面端退出确认响应")
	}
	var ack struct {
		OK       bool `json:"ok"`
		Quitting bool `json:"quitting"`
	}
	if err := json.Unmarshal(buf[:read], &ack); err != nil || !ack.OK || !ack.Quitting {
		return fmt.Errorf("桌面端拒绝退出更新请求：%s", strings.TrimSpace(string(buf[:read])))
	}
	return nil
}

func winUpdIsServiceRunning(name string) bool {
	scm, _, _ := procOpenSCManagerWinUpd.Call(0, 0, winUpdSCManagerConnect)
	if scm == 0 {
		return false
	}
	defer procCloseSvcHandleWinUpd.Call(scm)
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return false
	}
	svc, _, _ := procOpenServiceWinUpd.Call(scm, uintptr(unsafe.Pointer(namePtr)), winUpdServiceQueryStatus)
	if svc == 0 {
		return false
	}
	defer procCloseSvcHandleWinUpd.Call(svc)
	var ssp winUpdServiceStatusProcess
	var needed uint32
	r1, _, _ := procQuerySvcStatusExWinUpd.Call(svc, 0, uintptr(unsafe.Pointer(&ssp)), unsafe.Sizeof(ssp), uintptr(unsafe.Pointer(&needed)))
	return r1 != 0 && ssp.CurrentState == winUpdServiceRunning
}

func winUpdStopService(name string, timeout time.Duration) error {
	scm, _, e1 := procOpenSCManagerWinUpd.Call(0, 0, winUpdSCManagerConnect)
	if scm == 0 {
		return e1
	}
	defer procCloseSvcHandleWinUpd.Call(scm)
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	svc, _, e2 := procOpenServiceWinUpd.Call(scm, uintptr(unsafe.Pointer(namePtr)), winUpdServiceStop|winUpdServiceQueryStatus)
	if svc == 0 {
		return e2
	}
	defer procCloseSvcHandleWinUpd.Call(svc)
	var st winUpdServiceStatus
	r1, _, e3 := procControlServiceWinUpd.Call(svc, winUpdControlStop, uintptr(unsafe.Pointer(&st)))
	if r1 == 0 && e3 != winUpdErrServiceNotActive {
		return e3
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var ssp winUpdServiceStatusProcess
		var needed uint32
		if ok, _, _ := procQuerySvcStatusExWinUpd.Call(svc, 0, uintptr(unsafe.Pointer(&ssp)), unsafe.Sizeof(ssp), uintptr(unsafe.Pointer(&needed))); ok != 0 && ssp.CurrentState == winUpdServiceStopped {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return errors.New("stop service timeout")
}

func winUpdStartService(name string, timeout time.Duration) error {
	scm, _, e1 := procOpenSCManagerWinUpd.Call(0, 0, winUpdSCManagerConnect)
	if scm == 0 {
		return e1
	}
	defer procCloseSvcHandleWinUpd.Call(scm)
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	svc, _, e2 := procOpenServiceWinUpd.Call(scm, uintptr(unsafe.Pointer(namePtr)), winUpdServiceStart|winUpdServiceQueryStatus)
	if svc == 0 {
		return e2
	}
	defer procCloseSvcHandleWinUpd.Call(svc)
	r1, _, e3 := procStartServiceWinUpd.Call(svc, 0, 0)
	if r1 == 0 && e3 != winUpdErrServiceRunning {
		return e3
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var ssp winUpdServiceStatusProcess
		var needed uint32
		if ok, _, _ := procQuerySvcStatusExWinUpd.Call(svc, 0, uintptr(unsafe.Pointer(&ssp)), unsafe.Sizeof(ssp), uintptr(unsafe.Pointer(&needed))); ok != 0 && ssp.CurrentState == winUpdServiceRunning {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return errors.New("start service timeout")
}

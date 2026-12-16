//go:build windows

package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/fileutil"
)

var (
	modAdvapi32WinSvc = syscall.NewLazyDLL("advapi32.dll")
	modShell32WinSvc  = syscall.NewLazyDLL("shell32.dll")
	modKernel32WinSvc = syscall.NewLazyDLL("kernel32.dll")

	procRegCreateKeyExW               = modAdvapi32WinSvc.NewProc("RegCreateKeyExW")
	procRegSetValueExW                = modAdvapi32WinSvc.NewProc("RegSetValueExW")
	procRegDeleteValueW               = modAdvapi32WinSvc.NewProc("RegDeleteValueW")
	procOpenSCManagerW                = modAdvapi32WinSvc.NewProc("OpenSCManagerW")
	procOpenServiceW                  = modAdvapi32WinSvc.NewProc("OpenServiceW")
	procCreateServiceW                = modAdvapi32WinSvc.NewProc("CreateServiceW")
	procChangeServiceConfigW          = modAdvapi32WinSvc.NewProc("ChangeServiceConfigW")
	procChangeServiceConfig2W         = modAdvapi32WinSvc.NewProc("ChangeServiceConfig2W")
	procStartServiceW                 = modAdvapi32WinSvc.NewProc("StartServiceW")
	procControlService                = modAdvapi32WinSvc.NewProc("ControlService")
	procDeleteService                 = modAdvapi32WinSvc.NewProc("DeleteService")
	procCloseServiceHandle            = modAdvapi32WinSvc.NewProc("CloseServiceHandle")
	procQueryServiceStatusEx          = modAdvapi32WinSvc.NewProc("QueryServiceStatusEx")
	procQueryServiceConfigW           = modAdvapi32WinSvc.NewProc("QueryServiceConfigW")
	procStartServiceCtrlDispatcherW   = modAdvapi32WinSvc.NewProc("StartServiceCtrlDispatcherW")
	procRegisterServiceCtrlHandlerExW = modAdvapi32WinSvc.NewProc("RegisterServiceCtrlHandlerExW")
	procSetServiceStatus              = modAdvapi32WinSvc.NewProc("SetServiceStatus")

	procShellExecuteExW     = modShell32WinSvc.NewProc("ShellExecuteExW")
	procWaitForSingleObject = modKernel32WinSvc.NewProc("WaitForSingleObject")
	procGetExitCodeProcess  = modKernel32WinSvc.NewProc("GetExitCodeProcess")
	procOpenProcessWinSvc   = modKernel32WinSvc.NewProc("OpenProcess")
)

const (
	scManagerConnect   = 0x0001
	scManagerAllAccess = 0xF003F

	serviceQueryConfig = 0x0001
	serviceQueryStatus = 0x0004
	serviceStart       = 0x0010
	serviceStop        = 0x0020
	serviceDelete      = 0x00010000
	serviceAllAccess   = 0xF01FF

	serviceWin32OwnProcess = 0x00000010
	serviceAutoStart       = 0x00000002
	serviceErrorNormal     = 0x00000001
	serviceNoChange        = 0xFFFFFFFF

	serviceConfigDescription        = 1
	serviceConfigFailureActions     = 2
	serviceConfigFailureActionsFlag = 4
	serviceConfigServiceSidInfo     = 5
	serviceSidTypeUnrestricted      = 1

	scActionRestart = 1

	scStatusProcessInfo = 0

	serviceStopped      = 1
	serviceStartPending = 2
	serviceStopPending  = 3
	serviceRunning      = 4

	serviceAcceptStop       = 0x00000001
	serviceAcceptShutdown   = 0x00000004
	serviceAcceptPowerEvent = 0x00000040

	serviceControlStop       = 1
	serviceControlInterrog   = 4
	serviceControlShutdown   = 5
	serviceControlPowerEvent = 13

	pbtApmSuspend         = 0x0004
	pbtApmResumeSuspend   = 0x0007
	pbtApmResumeAutomatic = 0x0012

	errFileNotFound                  syscall.Errno = 2
	errAccessDeniedWinSvc            syscall.Errno = 5
	errInsufficientBuffer            syscall.Errno = 122
	errServiceAlreadyRunning         syscall.Errno = 1056
	errServiceDoesNotExist           syscall.Errno = 1060
	errServiceNotActive              syscall.Errno = 1062
	errFailedServiceControllerConn   syscall.Errno = 1063
	errServiceSpecificError          uint32        = 1066
	errServiceMarkedForDelete        syscall.Errno = 1072
	errCancelled                     syscall.Errno = 1223
	errorCallNotImplemented          uint32        = 120
	winRestartExitCode               uint32        = 75
	seeMaskNoCloseProcess                          = 0x00000040
	seeMaskNoConsole                               = 0x00008000
	swHide                                         = 0
	waitInfinite                                   = 0xFFFFFFFF
	processQueryLimitedInfoWinSvc                  = 0x1000
	stillActiveWinSvc                              = 259
)

type serviceStatus struct {
	ServiceType             uint32
	CurrentState            uint32
	ControlsAccepted        uint32
	Win32ExitCode           uint32
	ServiceSpecificExitCode uint32
	CheckPoint              uint32
	WaitHint                uint32
}

type serviceStatusProcess struct {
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

type queryServiceConfigW struct {
	ServiceType      uint32
	StartType        uint32
	ErrorControl     uint32
	BinaryPathName   *uint16
	LoadOrderGroup   *uint16
	TagId            uint32
	Dependencies     *uint16
	ServiceStartName *uint16
	DisplayName      *uint16
}

type serviceDescriptionW struct {
	Description *uint16
}

type serviceSidInfo struct {
	ServiceSidType uint32
}

type scAction struct {
	Type  uint32
	Delay uint32
}

type serviceFailureActionsW struct {
	ResetPeriod uint32
	RebootMsg   *uint16
	Command     *uint16
	ActionsNum  uint32
	Actions     *scAction
}

type serviceFailureActionsFlag struct {
	FailureActionsOnNonCrashFailures uint32
}

type serviceTableEntryW struct {
	ServiceName *uint16
	ServiceProc uintptr
}

type shellExecuteInfoW struct {
	CbSize       uint32
	FMask        uint32
	Hwnd         uintptr
	LpVerb       *uint16
	LpFile       *uint16
	LpParameters *uint16
	LpDirectory  *uint16
	NShow        int32
	HInstApp     uintptr
	LpIDList     uintptr
	LpClass      *uint16
	HkeyClass    uintptr
	DwHotKey     uint32
	HIcon        uintptr
	HProcess     syscall.Handle
}

func resolveWindowsSiblingExe(currentBin, wantName string) (string, error) {
	absBin, err := resolveExecutablePath(currentBin)
	if err != nil {
		return "", err
	}
	if strings.EqualFold(filepath.Base(absBin), wantName) {
		return absBin, nil
	}
	candidate := filepath.Join(filepath.Dir(absBin), wantName)
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		return candidate, nil
	}
	return absBin, nil
}

// FindTrustedWindowsServiceBinary locates hs-prx.exe suitable for Windows System Service / UAC elevation
// and verifies its directory is NOT writable by non-administrators.
func FindTrustedWindowsServiceBinary(currentBin string) (string, error) {
	candidates := make([]string, 0, 2)
	if absBin, err := resolveExecutablePath(currentBin); err == nil {
		dir := filepath.Dir(absBin)
		sibling := filepath.Join(dir, "hs-prx.exe")
		if info, statErr := os.Stat(sibling); statErr == nil && !info.IsDir() {
			candidates = append(candidates, sibling)
		} else if strings.EqualFold(filepath.Base(absBin), "hs-prx.exe") {
			candidates = append(candidates, absBin)
		}
	}
	pfExe := filepath.Join(config.ProgramFilesDir(), "hs-prx.exe")
	if info, err := os.Stat(pfExe); err == nil && !info.IsDir() {
		dup := false
		for _, c := range candidates {
			if strings.EqualFold(filepath.Clean(c), filepath.Clean(pfExe)) {
				dup = true
				break
			}
		}
		if !dup {
			candidates = append(candidates, pfExe)
		}
	}
	if len(candidates) == 0 {
		return "", errors.New("未找到受保护的控制台服务程序 hs-prx.exe，请先使用机器级安装包（HS-PRX-*-machine-setup.exe）安装到 Program Files")
	}
	var lastErr error
	for _, c := range candidates {
		writable, err := fileutil.IsDirWritableByNonAdmins(filepath.Dir(c))
		if err != nil {
			lastErr = fmt.Errorf("检查安装目录权限失败（%s）：%w", filepath.Dir(c), err)
			continue
		}
		if err := ValidateWindowsServiceInstallPath(c, writable); err != nil {
			lastErr = err
			continue
		}
		return c, nil
	}
	if lastErr != nil {
		return "", lastErr
	}
	return "", errors.New("未找到位于受管理员保护目录中的 hs-prx.exe")
}

func installPrivilegedWindows(binPath string, paths config.Paths, opts InstallOptions) (Info, error) {
	if opts.Mode == "" {
		opts.Mode = "serve"
	}
	if opts.Mode != "serve" && opts.Mode != "app" {
		return Info{}, fmt.Errorf("无效的自启模式 %q（仅支持 serve 或 app）", opts.Mode)
	}
	if opts.System && opts.Mode == "app" {
		return Info{}, errors.New("系统级开机自启仅支持后台服务模式，登录后托盘自启无需管理员权限")
	}
	if !opts.System {
		// HKCU\...\Run never needs UAC elevation.
		if _, err := installWindows(binPath, paths, opts); err != nil {
			return Info{}, err
		}
		return CombinedStatus()
	}
	svcBin, err := FindTrustedWindowsServiceBinary(binPath)
	if err != nil {
		return Info{}, err
	}
	if isProcessElevated() {
		if _, err := installWindows(svcBin, config.SystemPaths(), opts); err != nil {
			return Info{}, err
		}
		return CombinedStatus()
	}
	args := []string{"--scope", "system", "daemon", "install", "--system", "--mode", "serve"}
	if opts.EnableTUN {
		args = append(args, "--tun")
	}
	if err := runWindowsElevatedHelper(svcBin, args); err != nil {
		return Info{}, err
	}
	return CombinedStatus()
}

func uninstallPrivilegedWindows(binPath string) (Info, error) {
	_, _ = uninstallWindows(false)
	sysInfo, err := statusWindows(true)
	if err == nil && sysInfo.Installed {
		if isProcessElevated() {
			if _, err := uninstallWindows(true); err != nil {
				return Info{}, err
			}
		} else {
			svcBin, ferr := FindTrustedWindowsServiceBinary(binPath)
			if ferr != nil {
				return Info{}, fmt.Errorf("卸载 Windows 系统服务需要管理员权限，且未找到受保护目录中的 hs-prx.exe：%w", ferr)
			}
			if err := runWindowsElevatedHelper(svcBin, []string{"--scope", "system", "daemon", "uninstall", "--system"}); err != nil {
				return Info{}, err
			}
		}
	}
	return CombinedStatus()
}

func runWindowsElevatedHelper(absBin string, args []string) error {
	writable, err := fileutil.IsDirWritableByNonAdmins(filepath.Dir(absBin))
	if err != nil {
		return fmt.Errorf("校验提权目标目录权限失败：%w", err)
	}
	if err := ValidateWindowsServiceInstallPath(absBin, writable); err != nil {
		return err
	}
	verbPtr, err := syscall.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	filePtr, err := syscall.UTF16PtrFromString(absBin)
	if err != nil {
		return err
	}
	paramsStr := BuildWindowsCommandLine(args)
	paramsPtr, err := syscall.UTF16PtrFromString(paramsStr)
	if err != nil {
		return err
	}
	dirPtr, err := syscall.UTF16PtrFromString(filepath.Dir(absBin))
	if err != nil {
		return err
	}
	sei := shellExecuteInfoW{
		CbSize:       uint32(unsafe.Sizeof(shellExecuteInfoW{})),
		FMask:        seeMaskNoCloseProcess | seeMaskNoConsole,
		LpVerb:       verbPtr,
		LpFile:       filePtr,
		LpParameters: paramsPtr,
		LpDirectory:  dirPtr,
		NShow:        swHide,
	}
	r1, _, e1 := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	runtime.KeepAlive(verbPtr)
	runtime.KeepAlive(filePtr)
	runtime.KeepAlive(paramsPtr)
	runtime.KeepAlive(dirPtr)
	if r1 == 0 {
		if e1 == errCancelled {
			return ErrAuthCanceled
		}
		return fmt.Errorf("请求 Windows 管理员（UAC）授权失败：%w", e1)
	}
	if sei.HProcess == 0 {
		return nil
	}
	defer syscall.CloseHandle(sei.HProcess)
	_, _, _ = procWaitForSingleObject.Call(uintptr(sei.HProcess), waitInfinite)
	var exitCode uint32
	if r2, _, _ := procGetExitCodeProcess.Call(uintptr(sei.HProcess), uintptr(unsafe.Pointer(&exitCode))); r2 != 0 && exitCode != 0 {
		return fmt.Errorf("管理员提权任务执行失败（退出码 %d）", exitCode)
	}
	return nil
}

func installWindows(binPath string, paths config.Paths, opts InstallOptions) (Info, error) {
	if !opts.System {
		return installWindowsUser(binPath, opts)
	}
	return installWindowsSystem(binPath, paths, opts)
}

func installWindowsUser(binPath string, opts InstallOptions) (Info, error) {
	wantExe := "hs-prx.exe"
	if opts.Mode == "app" {
		wantExe = "HS-PRX-Desktop.exe"
	}
	targetExe, err := resolveWindowsSiblingExe(binPath, wantExe)
	if err != nil {
		return Info{}, err
	}
	cmdLine := BuildWindowsUserRunCommand(targetExe, opts.Mode)
	if err := setWindowsRunRegistryValue(cmdLine); err != nil {
		return Info{}, fmt.Errorf("写入当前用户登录自启注册表失败：%w", err)
	}
	return statusWindows(false)
}

func installWindowsSystem(binPath string, _ config.Paths, opts InstallOptions) (Info, error) {
	if !isProcessElevated() {
		return Info{}, errors.New("安装或修改 Windows 系统服务需要管理员权限，请以管理员身份运行终端或通过 UAC 授权执行")
	}
	svcBin, err := FindTrustedWindowsServiceBinary(binPath)
	if err != nil {
		return Info{}, err
	}

	// System service always uses machine-wide protected %ProgramData%\HS-PRX directories.
	sysPaths := config.SystemPaths()
	if err := ensureWindowsSystemDirs(sysPaths); err != nil {
		return Info{}, fmt.Errorf("初始化系统服务数据目录失败：%w", err)
	}

	scm, err := openSCManager(scManagerAllAccess)
	if err != nil {
		return Info{}, fmt.Errorf("连接 Windows 服务控制管理器（SCM）失败：%w", err)
	}
	defer closeServiceHandle(scm)

	svcCmd := BuildWindowsServiceCommand(svcBin)
	startName, accountLabel := SelectWindowsServiceAccount(opts.EnableTUN)

	svc, openErr := openService(scm, WindowsServiceName, serviceAllAccess)
	if openErr != nil {
		if !errors.Is(openErr, errServiceDoesNotExist) {
			return Info{}, fmt.Errorf("打开已有 Windows 服务失败：%w", openErr)
		}
		svc, err = createWindowsService(scm, WindowsServiceName, WindowsServiceDisplayName, svcCmd, startName)
		if err != nil {
			return Info{}, fmt.Errorf("创建 Windows 系统服务失败：%w", err)
		}
	} else {
		// Service already exists: MUST reach SERVICE_STOPPED cleanly before mutating binary/account config.
		if serr := stopServiceAndWait(svc, 15*time.Second); serr != nil {
			closeServiceHandle(svc)
			return Info{}, fmt.Errorf("更新服务配置前停止旧的 Windows 系统服务失败（原配置未改动）：%w", serr)
		}
		if err := changeWindowsServiceConfig(svc, WindowsServiceDisplayName, svcCmd, startName); err != nil {
			closeServiceHandle(svc)
			return Info{}, fmt.Errorf("更新 Windows 系统服务配置失败：%w", err)
		}
	}
	defer closeServiceHandle(svc)

	// Best-effort harden service metadata, SID info, and automatic failure recovery.
	_ = setWindowsServiceDescription(svc, WindowsServiceDescription)
	_ = setWindowsServiceSIDInfo(svc)
	_ = setWindowsServiceFailureActions(svc)

	// Re-apply protected DACL AFTER CreateServiceW + SERVICE_SID_TYPE_UNRESTRICTED so that
	// NT SERVICE\HS-PRX SID is resolved and granted full control on %ProgramData%\HS-PRX.
	if err := ensureWindowsSystemDirs(sysPaths); err != nil {
		return Info{}, fmt.Errorf("配置系统服务目录权限（%s）失败：%w", accountLabel, err)
	}

	if err := startWindowsServiceAndWait(svc, 15*time.Second); err != nil {
		return Info{}, fmt.Errorf("启动 Windows 系统服务（账号 %s）失败：%w", accountLabel, err)
	}
	return statusWindows(true)
}

func ensureWindowsSystemDirs(paths config.Paths) error {
	root := filepath.Dir(paths.ConfigDir)
	for _, dir := range []string{
		root,
		paths.ConfigDir,
		paths.DataDir,
		paths.BinDir,
		paths.RulesDir,
		paths.RuntimeDir,
	} {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		if err := fileutil.EnsureSystemPrivateDir(dir); err != nil {
			return err
		}
	}
	return nil
}

func uninstallWindows(system bool) (Info, error) {
	if !system {
		if err := deleteWindowsRunRegistryValue(); err != nil && !errors.Is(err, errFileNotFound) {
			return Info{}, fmt.Errorf("删除用户登录自启注册表项失败：%w", err)
		}
		return statusWindows(false)
	}
	if !isProcessElevated() {
		return Info{}, errors.New("卸载 Windows 系统服务需要管理员权限，请以管理员身份运行终端")
	}
	scm, err := openSCManager(scManagerConnect)
	if err != nil {
		return Info{}, fmt.Errorf("连接 Windows SCM 失败：%w", err)
	}
	defer closeServiceHandle(scm)

	svc, err := openService(scm, WindowsServiceName, serviceStop|serviceQueryStatus|serviceDelete)
	if err != nil {
		if errors.Is(err, errServiceDoesNotExist) {
			return statusWindows(true)
		}
		return Info{}, fmt.Errorf("打开 Windows 系统服务失败：%w", err)
	}
	defer closeServiceHandle(svc)

	_ = stopServiceAndWait(svc, 12*time.Second)
	r1, _, e1 := procDeleteService.Call(svc)
	if r1 == 0 && e1 != errServiceMarkedForDelete {
		return Info{}, fmt.Errorf("删除 Windows 系统服务失败：%w", e1)
	}
	return statusWindows(true)
}

func statusWindows(system bool) (Info, error) {
	if !system {
		return statusWindowsUser()
	}
	return statusWindowsSystem()
}

func statusWindowsUser() (Info, error) {
	info := Info{
		Platform:    "windows",
		Scope:       "user",
		ServiceFile: WindowsRunDisplayPath,
		UserFile:    WindowsRunDisplayPath,
	}
	val, exists, err := readWindowsRunRegistryValue()
	if err != nil {
		return info, nil
	}
	if !exists || strings.TrimSpace(val) == "" {
		return info, nil
	}
	info.Installed = true
	info.UserInstalled = true
	info.RebootReady = true
	if strings.Contains(strings.ToLower(val), "--minimized") || strings.Contains(strings.ToLower(val), "hs-prx-desktop.exe") {
		info.Mode = "app"
		info.Detail = "登录后自动启动并驻留任务栏托盘"
	} else {
		info.Mode = "serve"
		info.Detail = "登录后自动启动后台代理服务"
	}
	// Check live user desktop or instance lock PID to report accurate Running state.
	if paths, perr := config.ResolvePathsForScope(config.ScopeUser); perr == nil {
		if pid := ReadDesktopLockPID(paths.RuntimeDir); pid > 0 && winProcessAlive(pid) {
			info.Running = true
			info.UserRunning = true
			info.PID = pid
		} else if pid := readLockPID(filepath.Join(paths.RuntimeDir, "hs-prx.lock")); pid > 0 && winProcessAlive(pid) {
			info.Running = true
			info.UserRunning = true
			info.PID = pid
		}
	}
	return info, nil
}

func statusWindowsSystem() (Info, error) {
	info := Info{
		Platform:    "windows",
		Scope:       "system",
		ServiceFile: WindowsSCMDisplayPath,
		SystemFile:  WindowsSCMDisplayPath,
	}
	// Read-only SCM query works for standard non-admin users as well.
	scm, err := openSCManager(scManagerConnect)
	if err != nil {
		return info, nil
	}
	defer closeServiceHandle(scm)

	svc, err := openService(scm, WindowsServiceName, serviceQueryStatus|serviceQueryConfig)
	if err != nil {
		if errors.Is(err, errServiceDoesNotExist) {
			return info, nil
		}
		if errors.Is(err, errAccessDeniedWinSvc) {
			info.Warning = "无法读取 Windows 系统服务状态（权限受限）"
		}
		return info, nil
	}
	defer closeServiceHandle(svc)

	info.Installed = true
	info.SystemInstalled = true
	info.Mode = "serve"

	if ssp, qerr := queryServiceStatusProcess(svc); qerr == nil {
		if ssp.CurrentState == serviceRunning {
			info.Running = true
			info.SystemRunning = true
			info.PID = int(ssp.ProcessId)
		}
	}
	if startType, account, cerr := queryServiceConfig(svc); cerr == nil {
		info.RebootReady = startType == serviceAutoStart
		info.ServiceAccount = account
		if !info.RebootReady {
			info.Warning = "Windows 系统服务已安装但启动类型非自动（Automatic），重启后不会自动启动"
		}
	}
	acctDesc := info.ServiceAccount
	if acctDesc == "" {
		acctDesc = WindowsServiceLocalSystem
	}
	if info.Running && info.PID > 0 {
		info.Detail = fmt.Sprintf("Windows 系统服务运行中（PID %d，账号 %s）", info.PID, acctDesc)
	} else if info.Running {
		info.Detail = fmt.Sprintf("Windows 系统服务运行中（账号 %s）", acctDesc)
	} else {
		info.Detail = fmt.Sprintf("Windows 系统服务已安装（已停止，账号 %s）", acctDesc)
	}
	return info, nil
}

// --- HKCU\...\Run registry helpers ---

func setWindowsRunRegistryValue(value string) error {
	subKey, err := syscall.UTF16PtrFromString(WindowsRunRegKey)
	if err != nil {
		return err
	}
	var hKey syscall.Handle
	var disp uint32
	r1, _, _ := procRegCreateKeyExW.Call(
		uintptr(syscall.HKEY_CURRENT_USER),
		uintptr(unsafe.Pointer(subKey)),
		0,
		0,
		0,
		uintptr(syscall.KEY_SET_VALUE),
		0,
		uintptr(unsafe.Pointer(&hKey)),
		uintptr(unsafe.Pointer(&disp)),
	)
	if r1 != 0 {
		return syscall.Errno(r1)
	}
	defer syscall.RegCloseKey(hKey)

	valName, err := syscall.UTF16PtrFromString(WindowsRunRegValue)
	if err != nil {
		return err
	}
	data, err := syscall.UTF16FromString(value)
	if err != nil {
		return err
	}
	r2, _, _ := procRegSetValueExW.Call(
		uintptr(hKey),
		uintptr(unsafe.Pointer(valName)),
		0,
		uintptr(syscall.REG_SZ),
		uintptr(unsafe.Pointer(&data[0])),
		uintptr(len(data)*2),
	)
	runtime.KeepAlive(data)
	if r2 != 0 {
		return syscall.Errno(r2)
	}
	return nil
}

func deleteWindowsRunRegistryValue() error {
	subKey, err := syscall.UTF16PtrFromString(WindowsRunRegKey)
	if err != nil {
		return err
	}
	var hKey syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, subKey, 0, syscall.KEY_SET_VALUE, &hKey); err != nil {
		return err
	}
	defer syscall.RegCloseKey(hKey)

	valName, err := syscall.UTF16PtrFromString(WindowsRunRegValue)
	if err != nil {
		return err
	}
	r1, _, _ := procRegDeleteValueW.Call(uintptr(hKey), uintptr(unsafe.Pointer(valName)))
	if r1 != 0 {
		return syscall.Errno(r1)
	}
	return nil
}

func readWindowsRunRegistryValue() (string, bool, error) {
	subKey, err := syscall.UTF16PtrFromString(WindowsRunRegKey)
	if err != nil {
		return "", false, err
	}
	var hKey syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, subKey, 0, syscall.KEY_READ, &hKey); err != nil {
		if errors.Is(err, errFileNotFound) {
			return "", false, nil
		}
		return "", false, err
	}
	defer syscall.RegCloseKey(hKey)

	valName, err := syscall.UTF16PtrFromString(WindowsRunRegValue)
	if err != nil {
		return "", false, err
	}
	var typ uint32
	var n uint32
	if err := syscall.RegQueryValueEx(hKey, valName, nil, &typ, nil, &n); err != nil {
		if errors.Is(err, errFileNotFound) {
			return "", false, nil
		}
		return "", false, err
	}
	if n == 0 {
		return "", true, nil
	}
	buf := make([]uint16, n/2+1)
	if err := syscall.RegQueryValueEx(hKey, valName, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &n); err != nil {
		return "", false, err
	}
	return syscall.UTF16ToString(buf), true, nil
}

// --- SCM low-level wrappers ---

func openSCManager(access uint32) (uintptr, error) {
	r1, _, e1 := procOpenSCManagerW.Call(0, 0, uintptr(access))
	if r1 == 0 {
		return 0, e1
	}
	return r1, nil
}

func openService(scm uintptr, name string, access uint32) (uintptr, error) {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	r1, _, e1 := procOpenServiceW.Call(scm, uintptr(unsafe.Pointer(namePtr)), uintptr(access))
	if r1 == 0 {
		return 0, e1
	}
	return r1, nil
}

func closeServiceHandle(h uintptr) {
	if h != 0 {
		_, _, _ = procCloseServiceHandle.Call(h)
	}
}

func createWindowsService(scm uintptr, name, displayName, cmdLine, startName string) (uintptr, error) {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	dispPtr, err := syscall.UTF16PtrFromString(displayName)
	if err != nil {
		return 0, err
	}
	cmdPtr, err := syscall.UTF16PtrFromString(cmdLine)
	if err != nil {
		return 0, err
	}
	var startPtr *uint16
	var passPtr *uint16
	if strings.TrimSpace(startName) != "" {
		startPtr, err = syscall.UTF16PtrFromString(startName)
		if err != nil {
			return 0, err
		}
		passPtr, _ = syscall.UTF16PtrFromString("")
	}
	r1, _, e1 := procCreateServiceW.Call(
		scm,
		uintptr(unsafe.Pointer(namePtr)),
		uintptr(unsafe.Pointer(dispPtr)),
		uintptr(serviceAllAccess),
		uintptr(serviceWin32OwnProcess),
		uintptr(serviceAutoStart),
		uintptr(serviceErrorNormal),
		uintptr(unsafe.Pointer(cmdPtr)),
		0, // lpLoadOrderGroup
		0, // lpdwTagId
		0, // lpDependencies
		uintptr(unsafe.Pointer(startPtr)),
		uintptr(unsafe.Pointer(passPtr)),
	)
	runtime.KeepAlive(namePtr)
	runtime.KeepAlive(dispPtr)
	runtime.KeepAlive(cmdPtr)
	runtime.KeepAlive(startPtr)
	runtime.KeepAlive(passPtr)
	if r1 == 0 {
		return 0, e1
	}
	return r1, nil
}

func changeWindowsServiceConfig(svc uintptr, displayName, cmdLine, startName string) error {
	dispPtr, err := syscall.UTF16PtrFromString(displayName)
	if err != nil {
		return err
	}
	cmdPtr, err := syscall.UTF16PtrFromString(cmdLine)
	if err != nil {
		return err
	}
	acct := startName
	if strings.TrimSpace(acct) == "" {
		acct = WindowsServiceLocalSystem
	}
	startPtr, err := syscall.UTF16PtrFromString(acct)
	if err != nil {
		return err
	}
	passPtr, _ := syscall.UTF16PtrFromString("")
	r1, _, e1 := procChangeServiceConfigW.Call(
		svc,
		uintptr(serviceWin32OwnProcess),
		uintptr(serviceAutoStart),
		uintptr(serviceErrorNormal),
		uintptr(unsafe.Pointer(cmdPtr)),
		0,
		0,
		0,
		uintptr(unsafe.Pointer(startPtr)),
		uintptr(unsafe.Pointer(passPtr)),
		uintptr(unsafe.Pointer(dispPtr)),
	)
	runtime.KeepAlive(dispPtr)
	runtime.KeepAlive(cmdPtr)
	runtime.KeepAlive(startPtr)
	runtime.KeepAlive(passPtr)
	if r1 == 0 {
		return e1
	}
	return nil
}

func setWindowsServiceDescription(svc uintptr, desc string) error {
	p, err := syscall.UTF16PtrFromString(desc)
	if err != nil {
		return err
	}
	sd := serviceDescriptionW{Description: p}
	r1, _, e1 := procChangeServiceConfig2W.Call(svc, uintptr(serviceConfigDescription), uintptr(unsafe.Pointer(&sd)))
	runtime.KeepAlive(p)
	runtime.KeepAlive(&sd)
	if r1 == 0 {
		return e1
	}
	return nil
}

func setWindowsServiceSIDInfo(svc uintptr) error {
	info := serviceSidInfo{ServiceSidType: serviceSidTypeUnrestricted}
	r1, _, e1 := procChangeServiceConfig2W.Call(svc, uintptr(serviceConfigServiceSidInfo), uintptr(unsafe.Pointer(&info)))
	runtime.KeepAlive(&info)
	if r1 == 0 {
		return e1
	}
	return nil
}

func setWindowsServiceFailureActions(svc uintptr) error {
	actions := [3]scAction{
		{Type: scActionRestart, Delay: 5000},
		{Type: scActionRestart, Delay: 15000},
		{Type: scActionRestart, Delay: 60000},
	}
	fa := serviceFailureActionsW{
		ResetPeriod: 86400,
		ActionsNum:  uint32(len(actions)),
		Actions:     &actions[0],
	}
	r1, _, e1 := procChangeServiceConfig2W.Call(svc, uintptr(serviceConfigFailureActions), uintptr(unsafe.Pointer(&fa)))
	runtime.KeepAlive(&actions)
	runtime.KeepAlive(&fa)
	if r1 == 0 {
		return e1
	}
	flag := serviceFailureActionsFlag{FailureActionsOnNonCrashFailures: 1}
	_, _, _ = procChangeServiceConfig2W.Call(svc, uintptr(serviceConfigFailureActionsFlag), uintptr(unsafe.Pointer(&flag)))
	runtime.KeepAlive(&flag)
	return nil
}

func queryServiceStatusProcess(svc uintptr) (serviceStatusProcess, error) {
	var ssp serviceStatusProcess
	var needed uint32
	r1, _, e1 := procQueryServiceStatusEx.Call(
		svc,
		uintptr(scStatusProcessInfo),
		uintptr(unsafe.Pointer(&ssp)),
		unsafe.Sizeof(ssp),
		uintptr(unsafe.Pointer(&needed)),
	)
	if r1 == 0 {
		return ssp, e1
	}
	return ssp, nil
}

func queryServiceConfig(svc uintptr) (startType uint32, account string, err error) {
	var needed uint32
	r1, _, e1 := procQueryServiceConfigW.Call(svc, 0, 0, uintptr(unsafe.Pointer(&needed)))
	if r1 == 0 && e1 != errInsufficientBuffer {
		return 0, "", e1
	}
	if needed == 0 {
		needed = 4096
	}
	buf := make([]byte, needed)
	r2, _, e2 := procQueryServiceConfigW.Call(svc, uintptr(unsafe.Pointer(&buf[0])), uintptr(needed), uintptr(unsafe.Pointer(&needed)))
	if r2 == 0 {
		return 0, "", e2
	}
	cfg := (*queryServiceConfigW)(unsafe.Pointer(&buf[0]))
	acct := utf16PtrToString(cfg.ServiceStartName)
	runtime.KeepAlive(buf)
	return cfg.StartType, acct, nil
}

func startWindowsServiceAndWait(svc uintptr, timeout time.Duration) error {
	r1, _, e1 := procStartServiceW.Call(svc, 0, 0)
	if r1 == 0 {
		if e1 == errServiceAlreadyRunning {
			return errors.New("服务仍处于运行状态（未完成全新重启），请先确认旧服务已停止")
		}
		return e1
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		ssp, err := queryServiceStatusProcess(svc)
		if err == nil {
			if ssp.CurrentState == serviceRunning {
				return nil
			}
			if ssp.CurrentState == serviceStopped {
				return fmt.Errorf("服务启动后立即退出（Win32ExitCode=%d）", ssp.Win32ExitCode)
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return errors.New("等待 Windows 系统服务进入运行状态超时")
}

func stopServiceAndWait(svc uintptr, timeout time.Duration) error {
	var st serviceStatus
	r1, _, e1 := procControlService.Call(svc, uintptr(serviceControlStop), uintptr(unsafe.Pointer(&st)))
	if r1 == 0 {
		if e1 == errServiceNotActive {
			return nil
		}
		return e1
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		ssp, err := queryServiceStatusProcess(svc)
		if err == nil && ssp.CurrentState == serviceStopped {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return errors.New("等待 Windows 系统服务停止超时")
}

func utf16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	return syscall.UTF16ToString((*[1 << 16]uint16)(unsafe.Pointer(p))[:])
}

func winProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	r1, _, e1 := procOpenProcessWinSvc.Call(processQueryLimitedInfoWinSvc, 0, uintptr(uint32(pid)))
	if r1 == 0 {
		return e1 == errAccessDeniedWinSvc
	}
	h := syscall.Handle(r1)
	defer syscall.CloseHandle(h)
	var code uint32
	r2, _, _ := procGetExitCodeProcess.Call(uintptr(h), uintptr(unsafe.Pointer(&code)))
	return r2 != 0 && code == stillActiveWinSvc
}

func readLockPID(path string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	var pid int
	_, _ = fmt.Sscanf(strings.TrimSpace(string(b)), "%d", &pid)
	return pid
}

// --- Native Windows SCM ServiceMain / HandlerEx runtime ---

type scmServiceRunner struct {
	mu          sync.Mutex
	runFn       func(ready func(), stopCh <-chan struct{}, powerCh <-chan int) error
	statusH     uintptr
	curStatus   serviceStatus
	stopCh      chan struct{}
	stopOnce    sync.Once
	powerCh     chan int
	callbackErr error
}

var (
	activeSCMRunner *scmServiceRunner
	scmServiceMain  = syscall.NewCallback(winServiceMainProc)
	scmCtrlHandler  = syscall.NewCallback(winServiceCtrlHandlerProc)
)

// RunWindowsService connects the current process to the Windows Service Control Manager (SCM),
// manages SERVICE_START_PENDING / RUNNING / STOP_PENDING / STOPPED transitions, and forwards
// stop, shutdown, and power-resume events to runFn.
func RunWindowsService(runFn func(ready func(), stopCh <-chan struct{}, powerCh <-chan int) error) error {
	if runFn == nil {
		return errors.New("nil service run callback")
	}
	runner := &scmServiceRunner{
		runFn:   runFn,
		stopCh:  make(chan struct{}),
		powerCh: make(chan int, 8),
	}
	activeSCMRunner = runner

	namePtr, err := syscall.UTF16PtrFromString(WindowsServiceName)
	if err != nil {
		return err
	}
	table := [2]serviceTableEntryW{
		{ServiceName: namePtr, ServiceProc: scmServiceMain},
		{ServiceName: nil, ServiceProc: 0},
	}
	r1, _, e1 := procStartServiceCtrlDispatcherW.Call(uintptr(unsafe.Pointer(&table[0])))
	runtime.KeepAlive(namePtr)
	runtime.KeepAlive(&table)
	if r1 == 0 {
		if e1 == errFailedServiceControllerConn {
			return ErrNotServiceProcess
		}
		return fmt.Errorf("StartServiceCtrlDispatcherW 失败：%w", e1)
	}
	return runner.callbackErr
}

func (r *scmServiceRunner) setStatus(state, controls, win32Exit, specExit, checkpoint, waitHint uint32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.statusH == 0 {
		return
	}
	r.curStatus = serviceStatus{
		ServiceType:             serviceWin32OwnProcess,
		CurrentState:            state,
		ControlsAccepted:        controls,
		Win32ExitCode:           win32Exit,
		ServiceSpecificExitCode: specExit,
		CheckPoint:              checkpoint,
		WaitHint:                waitHint,
	}
	_, _, _ = procSetServiceStatus.Call(r.statusH, uintptr(unsafe.Pointer(&r.curStatus)))
}

func winServiceMainProc(_ uint32, _ **uint16) uintptr {
	r := activeSCMRunner
	if r == nil {
		return 0
	}
	namePtr, err := syscall.UTF16PtrFromString(WindowsServiceName)
	if err != nil {
		return 0
	}
	h, _, _ := procRegisterServiceCtrlHandlerExW.Call(
		uintptr(unsafe.Pointer(namePtr)),
		scmCtrlHandler,
		0,
	)
	runtime.KeepAlive(namePtr)
	if h == 0 {
		return 0
	}
	r.mu.Lock()
	r.statusH = h
	r.mu.Unlock()

	r.setStatus(serviceStartPending, 0, 0, 0, 1, 15000)

	readyCalled := false
	readyFn := func() {
		readyCalled = true
		r.setStatus(
			serviceRunning,
			serviceAcceptStop|serviceAcceptShutdown|serviceAcceptPowerEvent,
			0, 0, 0, 0,
		)
	}

	runErr := r.runFn(readyFn, r.stopCh, r.powerCh)
	r.callbackErr = runErr

	switch {
	case errors.Is(runErr, ErrServiceRestartRequested):
		// Non-zero service-specific exit code triggers SCM FailureActionsOnNonCrashFailures restart.
		r.setStatus(serviceStopped, 0, errServiceSpecificError, winRestartExitCode, 0, 0)
	case runErr != nil:
		r.setStatus(serviceStopped, 0, 1, 0, 0, 0)
	default:
		if !readyCalled {
			r.setStatus(serviceStopped, 0, 0, 0, 0, 0)
		} else {
			r.setStatus(serviceStopped, 0, 0, 0, 0, 0)
		}
	}
	return 0
}

func winServiceCtrlHandlerProc(control, eventType uint32, _, _ uintptr) uintptr {
	r := activeSCMRunner
	if r == nil {
		return 0
	}
	switch control {
	case serviceControlStop, serviceControlShutdown:
		r.setStatus(serviceStopPending, 0, 0, 0, 1, 15000)
		r.stopOnce.Do(func() { close(r.stopCh) })
		return 0
	case serviceControlInterrog:
		r.mu.Lock()
		st := r.curStatus
		h := r.statusH
		r.mu.Unlock()
		if h != 0 {
			_, _, _ = procSetServiceStatus.Call(h, uintptr(unsafe.Pointer(&st)))
		}
		return 0
	case serviceControlPowerEvent:
		switch eventType {
		case pbtApmSuspend:
			select {
			case r.powerCh <- WindowsPowerEventSleep:
			default:
			}
		case pbtApmResumeSuspend, pbtApmResumeAutomatic:
			select {
			case r.powerCh <- WindowsPowerEventWake:
			default:
			}
		}
		return 0
	default:
		return uintptr(errorCallNotImplemented)
	}
}

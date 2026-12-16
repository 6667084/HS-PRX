//go:build windows

package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	modKernel32CLI            = syscall.NewLazyDLL("kernel32.dll")
	modAdvapi32CLI            = syscall.NewLazyDLL("advapi32.dll")
	procOpenProcessCLI        = modKernel32CLI.NewProc("OpenProcess")
	procGetExitCodeProcessCLI = modKernel32CLI.NewProc("GetExitCodeProcess")
	procGetTokenInfoCLI       = modAdvapi32CLI.NewProc("GetTokenInformation")
)

const (
	processQueryLimitedInfo     = 0x1000
	stillActiveExitCode         = 259
	winErrAccessDenied          = syscall.Errno(5)
	winTokenElevationClass      = 20
	wsaEAccesCLI                = syscall.Errno(10013)
	wsaEAddrInUseCLI            = syscall.Errno(10048)
	winCreateDetachedNewProcess = 0x00000008 | 0x00000200
)

type tokenElevationCLI struct {
	TokenIsElevated uint32
}

func stopSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}

func isProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	r1, _, e1 := procOpenProcessCLI.Call(processQueryLimitedInfo, 0, uintptr(uint32(pid)))
	if r1 == 0 {
		// ERROR_ACCESS_DENIED means the process exists under a higher privilege account (e.g. Windows Service).
		return e1 == winErrAccessDenied
	}
	h := syscall.Handle(r1)
	defer syscall.CloseHandle(h)
	var code uint32
	r2, _, _ := procGetExitCodeProcessCLI.Call(uintptr(h), uintptr(unsafe.Pointer(&code)))
	return r2 != 0 && code == stillActiveExitCode
}

func isElevated() bool {
	tok, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return false
	}
	defer tok.Close()
	var elev tokenElevationCLI
	var retLen uint32
	r1, _, _ := procGetTokenInfoCLI.Call(
		uintptr(tok),
		winTokenElevationClass,
		uintptr(unsafe.Pointer(&elev)),
		unsafe.Sizeof(elev),
		uintptr(unsafe.Pointer(&retLen)),
	)
	return r1 != 0 && elev.TokenIsElevated != 0
}

func isAddrUnavailableErr(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	return errno == wsaEAddrInUseCLI || errno == wsaEAccesCLI
}

// launchSiblingDesktop handles `hs-prx app` invoked from the Windows console executable:
// it strictly looks for HS-PRX-Desktop.exe in the SAME directory as hs-prx.exe (never PATH)
// and launches it detached without silently falling back to cmdServe.
func launchSiblingDesktop(args []string) (int, bool) {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误：无法定位当前程序目录：%v\n", err)
		return 1, true
	}
	sibling := filepath.Join(filepath.Dir(exe), "HS-PRX-Desktop.exe")
	info, err := os.Stat(sibling)
	if err != nil || info.IsDir() {
		fmt.Fprintf(os.Stderr, "错误：未在同安装目录找到桌面程序 %s（当前为无头版或缺少桌面组件；如需命令行后台运行请执行 hs-prx serve）\n", sibling)
		return 1, true
	}
	cmd := exec.Command(sibling, append([]string{"app"}, args...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: winCreateDetachedNewProcess,
	}
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "错误：启动桌面程序 %s 失败：%v\n", sibling, err)
		return 1, true
	}
	return 0, true
}

func maybeRunWindowsService() (int, bool) {
	return 0, false
}

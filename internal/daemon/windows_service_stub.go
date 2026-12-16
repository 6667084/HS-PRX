//go:build !windows

package daemon

import (
	"fmt"
	"runtime"

	"github.com/6667084/HS-PRX/internal/config"
)

func installWindows(_ string, _ config.Paths, _ InstallOptions) (Info, error) {
	return Info{}, fmt.Errorf("当前操作系统 %s 不支持 Windows 服务操作", runtime.GOOS)
}

func uninstallWindows(_ bool) (Info, error) {
	return Info{}, fmt.Errorf("当前操作系统 %s 不支持 Windows 服务操作", runtime.GOOS)
}

func statusWindows(_ bool) (Info, error) {
	return Info{}, fmt.Errorf("当前操作系统 %s 不支持 Windows 服务操作", runtime.GOOS)
}

func installPrivilegedWindows(_ string, _ config.Paths, _ InstallOptions) (Info, error) {
	return Info{}, fmt.Errorf("当前操作系统 %s 不支持 Windows 服务操作", runtime.GOOS)
}

func uninstallPrivilegedWindows(_ string) (Info, error) {
	return Info{}, fmt.Errorf("当前操作系统 %s 不支持 Windows 服务操作", runtime.GOOS)
}

func runWindowsElevatedHelper(_ string, _ []string) error {
	return fmt.Errorf("当前操作系统 %s 不支持 Windows UAC 提权", runtime.GOOS)
}

// RunWindowsService is a Windows-only SCM dispatcher stub on non-Windows hosts.
func RunWindowsService(_ func(ready func(), stopCh <-chan struct{}, powerCh <-chan int) error) error {
	return ErrNotServiceProcess
}

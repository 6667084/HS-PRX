//go:build !windows

package daemon

import (
	"fmt"
	"runtime"
)

// MigrateWindowsToService is only supported on Windows.
func MigrateWindowsToService(_ string, _ WindowsMigrateOptions) (WindowsMigrateReport, error) {
	return WindowsMigrateReport{}, fmt.Errorf("当前操作系统 %s 不支持迁移为 Windows 系统服务", runtime.GOOS)
}

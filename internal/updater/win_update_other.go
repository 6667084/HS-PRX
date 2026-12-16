//go:build !windows

package updater

import (
	"context"
	"fmt"
	"runtime"
)

func (m *Manager) updateAppWindows(_ context.Context, _ InstallKind) (AppResult, error) {
	return AppResult{}, fmt.Errorf("当前操作系统 %s 不支持 Windows 更新流程", runtime.GOOS)
}

func (m *Manager) updateAppMachineWindows(_ context.Context) (AppResult, error) {
	return AppResult{}, fmt.Errorf("当前操作系统 %s 不支持 Windows 机器级更新流程", runtime.GOOS)
}

// RunWindowsUpdateCoordinator is a Windows-only external update coordinator.
func RunWindowsUpdateCoordinator(_ []string) error {
	return fmt.Errorf("当前操作系统 %s 不支持 Windows 更新协调器", runtime.GOOS)
}

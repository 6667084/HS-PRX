//go:build !windows

package cli

import (
	"errors"
	"os"
	"syscall"
)

func stopSignals() []os.Signal {
	return []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP}
}

func isProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	// EPERM indicates the process is alive under another UID (e.g. system LaunchDaemon).
	return err == nil || errors.Is(err, syscall.EPERM)
}

func isElevated() bool {
	return os.Geteuid() == 0
}

func isAddrUnavailableErr(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE)
}

// launchSiblingDesktop is Windows-only (Unix ships desktop inside the single hs-prx binary).
func launchSiblingDesktop(_ []string) (int, bool) {
	return 0, false
}

func maybeRunWindowsService() (int, bool) {
	return 0, false
}

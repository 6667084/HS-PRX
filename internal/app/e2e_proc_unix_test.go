//go:build !windows

package app

import (
	"os/exec"
	"syscall"
)

func configureTestCoreCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func stopTestCoreCmd(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		_ = syscall.Kill(cmd.Process.Pid, syscall.SIGTERM)
		_, _ = cmd.Process.Wait()
	}
}

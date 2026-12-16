//go:build windows

package updater

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

const (
	winErrAccessDenied  syscall.Errno = 5
	winErrWriteProtect  syscall.Errno = 19
	winCreateNoWindow   uint32        = 0x08000000
	winDetachedProcess  uint32        = 0x00000008
	winCreateNewGroup   uint32        = 0x00000200
)

func isPermissionErr(err error) bool {
	if err == nil {
		return false
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno == winErrAccessDenied || errno == winErrWriteProtect
	}
	return errors.Is(err, os.ErrPermission)
}

func isReadOnlyFSErr(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && errno == winErrWriteProtect
}

// SpawnRelaunchHelperWithOptions launches a detached Windows process directly without shell scripts.
// On Windows, staged installer/portable upgrades are coordinated by the external updater coordinator
// spawned outside the install directory (see win_update_windows.go).
func SpawnRelaunchHelperWithOptions(opts RelaunchOptions) error {
	target := strings.TrimSpace(opts.TargetPath)
	if target == "" {
		return errors.New("缺少重启目标程序路径")
	}
	cmd := exec.Command(target, opts.OrigArgs...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: winDetachedProcess | winCreateNewGroup,
	}
	return cmd.Start()
}

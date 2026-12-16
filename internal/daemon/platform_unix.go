//go:build !windows

package daemon

import (
	"errors"
	"os"
	"syscall"
)

func isReadOnlyFSError(err error) bool {
	return errors.Is(err, syscall.EROFS)
}

func dirWritable(dir string) bool {
	return syscall.Access(dir, 2 /* W_OK */) == nil
}

func isProcessElevated() bool {
	return os.Geteuid() == 0
}

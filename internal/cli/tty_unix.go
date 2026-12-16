//go:build darwin || linux

package cli

import (
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

// isTerminalFD reports whether fd refers to a terminal by probing termios with ioctl.
// Using ioctl avoids the false positives of os.ModeCharDevice (e.g. /dev/null).
func isTerminalFD(fd uintptr) bool {
	var t syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(ioctlReadTermios), uintptr(unsafe.Pointer(&t)))
	return errno == 0
}

func setTerminalEcho(on bool) error {
	arg := "-echo"
	if on {
		arg = "echo"
	}
	cmd := exec.Command("stty", arg)
	cmd.Stdin = os.Stdin
	return cmd.Run()
}

func allowVisibleEchoFallback() bool {
	return true
}

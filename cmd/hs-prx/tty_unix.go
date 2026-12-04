//go:build darwin || linux

package main

import (
	"syscall"
	"unsafe"
)

// isTerminalFD reports whether fd refers to a terminal by asking for its termios settings.
// Unlike a character-device check this is false for /dev/null, which is what services and
// containers typically get as stdin.
func isTerminalFD(fd uintptr) bool {
	var t syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(ioctlReadTermios), uintptr(unsafe.Pointer(&t)))
	return errno == 0
}

//go:build windows

package app

import (
	"errors"
	"syscall"
)

const (
	wsaEConnAborted = syscall.Errno(10053) // WSAECONNABORTED
	wsaEConnReset   = syscall.Errno(10054) // WSAECONNRESET
)

func isOSConnClosedErr(err error) bool {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno == wsaEConnReset || errno == wsaEConnAborted
	}
	return false
}

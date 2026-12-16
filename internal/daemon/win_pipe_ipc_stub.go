//go:build !windows

package daemon

import "errors"

// WindowsServicePipeServer is a stub on non-Windows platforms.
type WindowsServicePipeServer struct{}

// StartWindowsServicePipeServer is a no-op stub on non-Windows platforms.
func StartWindowsServicePipeServer(_ func(clientIsAdmin bool) WindowsServicePipeInfo) (*WindowsServicePipeServer, error) {
	return nil, errors.New("windows service pipe is only supported on Windows")
}

// Close is a no-op stub on non-Windows platforms.
func (s *WindowsServicePipeServer) Close() error { return nil }

// QueryWindowsSystemServicePipe reports not available on non-Windows platforms.
func QueryWindowsSystemServicePipe() (WindowsServicePipeInfo, error) {
	return WindowsServicePipeInfo{}, errors.New("windows service pipe is only supported on Windows")
}

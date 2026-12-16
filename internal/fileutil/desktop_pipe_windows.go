//go:build windows

package fileutil

import (
	"os"
	"unsafe"
)

var procProcessIdToSessionIdFU = modKernel32.NewProc("ProcessIdToSessionId")

// DesktopActivatePipeName returns the canonical Named Pipe path for the current Windows user,
// logon session, and runtimeDir.
func DesktopActivatePipeName(runtimeDir string) string {
	sid, _ := CurrentUserSIDString()
	var sessionID uint32
	_, _, _ = procProcessIdToSessionIdFU.Call(uintptr(uint32(os.Getpid())), uintptr(unsafe.Pointer(&sessionID)))
	return DesktopActivatePipeNameFor(sid, sessionID, runtimeDir)
}

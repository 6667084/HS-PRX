//go:build windows

package app

import (
	"syscall"
	"unsafe"
)

var (
	modAdvapi32Priv             = syscall.NewLazyDLL("advapi32.dll")
	procGetTokenInformationPriv = modAdvapi32Priv.NewProc("GetTokenInformation")
)

const tokenElevationInfoClass = 20

type winTokenElevation struct {
	TokenIsElevated uint32
}

// isProcessElevated reports whether the current Windows process holds an elevated administrator
// or LocalSystem token capable of creating Wintun adapters and modifying system routes.
func isProcessElevated() bool {
	tok, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return false
	}
	defer tok.Close()
	var elev winTokenElevation
	var retLen uint32
	r1, _, _ := procGetTokenInformationPriv.Call(
		uintptr(tok),
		tokenElevationInfoClass,
		uintptr(unsafe.Pointer(&elev)),
		unsafe.Sizeof(elev),
		uintptr(unsafe.Pointer(&retLen)),
	)
	return r1 != 0 && elev.TokenIsElevated != 0
}

//go:build windows

package daemon

import (
	"errors"
	"os"
	"syscall"
	"unsafe"
)

const (
	errWriteProtect        syscall.Errno = 19
	tokenElevationInfoType               = 20
)

var (
	modAdvapi32Plat   = syscall.NewLazyDLL("advapi32.dll")
	procGetTokInfoSvc = modAdvapi32Plat.NewProc("GetTokenInformation")
)

type winTokenElevation struct {
	TokenIsElevated uint32
}

func isReadOnlyFSError(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && errno == errWriteProtect
}

func dirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".hs-prx-wprobe-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

func isProcessElevated() bool {
	tok, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return false
	}
	defer tok.Close()
	var elev winTokenElevation
	var retLen uint32
	r1, _, _ := procGetTokInfoSvc.Call(
		uintptr(tok),
		tokenElevationInfoType,
		uintptr(unsafe.Pointer(&elev)),
		unsafe.Sizeof(elev),
		uintptr(unsafe.Pointer(&retLen)),
	)
	return r1 != 0 && elev.TokenIsElevated != 0
}

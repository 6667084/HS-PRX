//go:build windows

package cli

import (
	"errors"
	"os"
	"sync"
	"syscall"
	"unsafe"
)

var (
	modKernel32TTY     = syscall.NewLazyDLL("kernel32.dll")
	procGetConsoleMode = modKernel32TTY.NewProc("GetConsoleMode")
	procSetConsoleMode = modKernel32TTY.NewProc("SetConsoleMode")

	winEchoMu      sync.Mutex
	winSavedMode   uint32
	winModeSaved   bool
)

const enableEchoInput uint32 = 0x0004

// isTerminalFD accurately checks whether fd refers to a Windows Console handle via GetConsoleMode
// (never wraps fd with os.NewFile, avoiding premature handle closure on GC).
func isTerminalFD(fd uintptr) bool {
	var mode uint32
	r1, _, _ := procGetConsoleMode.Call(fd, uintptr(unsafe.Pointer(&mode)))
	return r1 != 0
}

// setTerminalEcho toggles ENABLE_ECHO_INPUT on Windows stdin console.
func setTerminalEcho(on bool) error {
	h := os.Stdin.Fd()
	winEchoMu.Lock()
	defer winEchoMu.Unlock()

	if !on {
		var mode uint32
		r1, _, e1 := procGetConsoleMode.Call(h, uintptr(unsafe.Pointer(&mode)))
		if r1 == 0 {
			return e1
		}
		if !winModeSaved {
			winSavedMode = mode
			winModeSaved = true
		}
		newMode := mode &^ enableEchoInput
		r2, _, e2 := procSetConsoleMode.Call(h, uintptr(newMode))
		if r2 == 0 {
			return e2
		}
		return nil
	}

	if winModeSaved {
		mode := winSavedMode
		winModeSaved = false
		r1, _, e1 := procSetConsoleMode.Call(h, uintptr(mode))
		if r1 == 0 {
			return e1
		}
		return nil
	}
	var mode uint32
	r1, _, e1 := procGetConsoleMode.Call(h, uintptr(unsafe.Pointer(&mode)))
	if r1 == 0 {
		return e1
	}
	r2, _, e2 := procSetConsoleMode.Call(h, uintptr(mode|enableEchoInput))
	if r2 == 0 {
		return e2
	}
	return nil
}

// allowVisibleEchoFallback is false on Windows: if disabling console echo fails (e.g. non-Win32 PTY),
// refuse to silently accept plaintext passwords and instruct the user to use --pass-stdin / --pass-file.
func allowVisibleEchoFallback() bool {
	return false
}

var _ = errors.New

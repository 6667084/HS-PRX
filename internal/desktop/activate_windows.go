//go:build windows

package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/6667084/HS-PRX/internal/fileutil"
)

var (
	modKernel32Pipe         = syscall.NewLazyDLL("kernel32.dll")
	modAdvapi32Pipe         = syscall.NewLazyDLL("advapi32.dll")
	modUser32Pipe           = syscall.NewLazyDLL("user32.dll")
	procCreateNamedPipeW    = modKernel32Pipe.NewProc("CreateNamedPipeW")
	procConnectNamedPipe    = modKernel32Pipe.NewProc("ConnectNamedPipe")
	procDisconnectNamedPipe = modKernel32Pipe.NewProc("DisconnectNamedPipe")
	procWaitNamedPipeW      = modKernel32Pipe.NewProc("WaitNamedPipeW")
	procConvertSDDLToSDW    = modAdvapi32Pipe.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	procLocalFreePipe       = modKernel32Pipe.NewProc("LocalFree")
	procAllowSetFgWindow    = modUser32Pipe.NewProc("AllowSetForegroundWindow")
)

const (
	pipeAccessDuplex       = 0x00000003
	pipeTypeMessage        = 0x00000004
	pipeReadmodeMessage    = 0x00000002
	pipeWait               = 0x00000000
	pipeRejectRemoteClient = 0x00000008
	pipeUnlimitedInstances = 255
	errPipeConnected       = syscall.Errno(535)
	errPipeBusy            = syscall.Errno(231)
	sddlRev1               = 1
)

type pipeSecAttrs struct {
	Length             uint32
	SecurityDescriptor uintptr
	InheritHandle      uint32
}

// ActivatePipePath returns a per-user, per-session, per-runtimeDir Named Pipe name shared
// with the external Windows update coordinator via fileutil.DesktopActivatePipeName.
func ActivatePipePath(runtimeDir string) string {
	return fileutil.DesktopActivatePipeName(runtimeDir)
}

type winPipeHandlers struct {
	OnActivate      func()
	OnQueryStatus   func() map[string]any
	OnPrepareUpdate func() error
	OnQuitForUpdate func()
}

type winActivateServer struct {
	pipeName string
	mu       sync.Mutex
	closed   bool
	done     chan struct{}
}

func startWinActivateServer(runtimeDir string, h winPipeHandlers) *winActivateServer {
	pipeName := ActivatePipePath(runtimeDir)
	srv := &winActivateServer{
		pipeName: pipeName,
		done:     make(chan struct{}),
	}
	go srv.serveLoop(h)
	return srv
}

func (s *winActivateServer) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.mu.Unlock()
	// Dial briefly to unblock ConnectNamedPipe cleanly.
	_, _ = sendWinPipeCommand(s.pipeName, "noop", 300*time.Millisecond)
	select {
	case <-s.done:
	case <-time.After(1 * time.Second):
	}
}

func (s *winActivateServer) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func currentUserPipeSDDL() string {
	if sid, err := fileutil.CurrentUserSIDString(); err == nil && strings.HasPrefix(sid, "S-1-") {
		return fmt.Sprintf("D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GA;;;%s)", sid)
	}
	return "D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GA;;;CO)"
}

func (s *winActivateServer) createPipeInstance() (syscall.Handle, error) {
	namePtr, err := syscall.UTF16PtrFromString(s.pipeName)
	if err != nil {
		return syscall.InvalidHandle, err
	}
	sddlPtr, err := syscall.UTF16PtrFromString(currentUserPipeSDDL())
	if err != nil {
		return syscall.InvalidHandle, err
	}
	var sd uintptr
	r1, _, e1 := procConvertSDDLToSDW.Call(
		uintptr(unsafe.Pointer(sddlPtr)),
		sddlRev1,
		uintptr(unsafe.Pointer(&sd)),
		0,
	)
	if r1 == 0 {
		return syscall.InvalidHandle, fmt.Errorf("ConvertStringSecurityDescriptor: %w", e1)
	}
	defer procLocalFreePipe.Call(sd)

	sa := pipeSecAttrs{
		Length:             uint32(unsafe.Sizeof(pipeSecAttrs{})),
		SecurityDescriptor: sd,
	}
	mode := uint32(pipeTypeMessage | pipeReadmodeMessage | pipeWait | pipeRejectRemoteClient)
	h, _, e2 := procCreateNamedPipeW.Call(
		uintptr(unsafe.Pointer(namePtr)),
		pipeAccessDuplex,
		uintptr(mode),
		pipeUnlimitedInstances,
		8192,
		8192,
		2000,
		uintptr(unsafe.Pointer(&sa)),
	)
	if syscall.Handle(h) == syscall.InvalidHandle {
		return syscall.InvalidHandle, fmt.Errorf("CreateNamedPipeW: %w", e2)
	}
	return syscall.Handle(h), nil
}

func (s *winActivateServer) serveLoop(h winPipeHandlers) {
	defer close(s.done)
	for !s.isClosed() {
		pipeH, err := s.createPipeInstance()
		if err != nil {
			time.Sleep(250 * time.Millisecond)
			continue
		}
		r1, _, e1 := procConnectNamedPipe.Call(uintptr(pipeH), 0)
		if r1 == 0 && e1 != errPipeConnected {
			_ = syscall.CloseHandle(pipeH)
			continue
		}
		if s.isClosed() {
			_, _, _ = procDisconnectNamedPipe.Call(uintptr(pipeH))
			_ = syscall.CloseHandle(pipeH)
			return
		}
		s.handleClient(pipeH, h)
		_, _, _ = procDisconnectNamedPipe.Call(uintptr(pipeH))
		_ = syscall.CloseHandle(pipeH)
	}
}

func (s *winActivateServer) handleClient(pipeH syscall.Handle, h winPipeHandlers) {
	buf := make([]byte, 4096)
	var n uint32
	if err := syscall.ReadFile(pipeH, buf, &n, nil); err != nil || n == 0 {
		return
	}
	cmd := strings.TrimSpace(string(buf[:n]))
	resp := map[string]any{"ok": true}
	switch cmd {
	case "activate":
		if h.OnActivate != nil {
			h.OnActivate()
		}
	case "query-status":
		if h.OnQueryStatus != nil {
			resp["status"] = h.OnQueryStatus()
		}
		resp["pid"] = os.Getpid()
	case "prepare-update":
		if h.OnPrepareUpdate != nil {
			if err := h.OnPrepareUpdate(); err != nil {
				resp["ok"] = false
				resp["error"] = err.Error()
			}
		}
	case "quit-for-update":
		resp["quitting"] = true
		raw, _ := json.Marshal(resp)
		raw = append(raw, '\n')
		var written uint32
		_ = syscall.WriteFile(pipeH, raw, &written, nil)
		if h.OnQuitForUpdate != nil {
			go h.OnQuitForUpdate()
		}
		return
	case "noop":
		// Internal wakeup on Close.
	default:
		resp["ok"] = false
		resp["error"] = "unknown command"
	}
	raw, _ := json.Marshal(resp)
	raw = append(raw, '\n')
	var written uint32
	_ = syscall.WriteFile(pipeH, raw, &written, nil)
}

func sendWinPipeCommand(pipeName, cmd string, timeout time.Duration) (map[string]any, error) {
	namePtr, err := syscall.UTF16PtrFromString(pipeName)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	var h syscall.Handle
	for {
		var openErr error
		h, openErr = syscall.CreateFile(
			namePtr,
			syscall.GENERIC_READ|syscall.GENERIC_WRITE,
			0,
			nil,
			syscall.OPEN_EXISTING,
			0,
			0,
		)
		if openErr == nil {
			break
		}
		if errors.Is(openErr, errPipeBusy) && time.Now().Before(deadline) {
			waitMs := uint32(time.Until(deadline).Milliseconds())
			if waitMs > 500 {
				waitMs = 500
			}
			_, _, _ = procWaitNamedPipeW.Call(uintptr(unsafe.Pointer(namePtr)), uintptr(waitMs))
			continue
		}
		return nil, openErr
	}
	defer syscall.CloseHandle(h)

	payload := []byte(strings.TrimSpace(cmd) + "\n")
	var written uint32
	if err := syscall.WriteFile(h, payload, &written, nil); err != nil {
		return nil, err
	}
	buf := make([]byte, 4096)
	var n uint32
	if err := syscall.ReadFile(h, buf, &n, nil); err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(buf[:n], &out); err != nil {
		return nil, err
	}
	return out, nil
}

// RequestActivateWindows asks an existing same-user Windows desktop instance to bring its window forward.
func RequestActivateWindows(runtimeDir string, pid int) bool {
	if pid > 0 {
		_, _, _ = procAllowSetFgWindow.Call(uintptr(uint32(pid)))
	}
	res, err := sendWinPipeCommand(ActivatePipePath(runtimeDir), "activate", 2*time.Second)
	if err != nil {
		return false
	}
	ok, _ := res["ok"].(bool)
	return ok
}

// RequestQuitForUpdateWindows asks an existing same-user Windows desktop instance to shut down
// gracefully so a Per-User installer or portable updater can replace binaries without locked files.
func RequestQuitForUpdateWindows(runtimeDir string) error {
	_, err := sendWinPipeCommand(ActivatePipePath(runtimeDir), "quit-for-update", 3*time.Second)
	return err
}

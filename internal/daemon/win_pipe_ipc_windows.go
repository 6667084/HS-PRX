//go:build windows

package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

var (
	procCreateNamedPipeWIPC           = modKernel32WinSvc.NewProc("CreateNamedPipeW")
	procConnectNamedPipeIPC           = modKernel32WinSvc.NewProc("ConnectNamedPipe")
	procDisconnectNamedPipeIPC        = modKernel32WinSvc.NewProc("DisconnectNamedPipe")
	procWaitNamedPipeWIPC             = modKernel32WinSvc.NewProc("WaitNamedPipeW")
	procLocalFreeIPC                  = modKernel32WinSvc.NewProc("LocalFree")
	procImpersonateNamedPipeClientIPC = modAdvapi32WinSvc.NewProc("ImpersonateNamedPipeClient")
	procRevertToSelfIPC               = modAdvapi32WinSvc.NewProc("RevertToSelf")
	procOpenThreadTokenIPC            = modAdvapi32WinSvc.NewProc("OpenThreadToken")
	procCheckTokenMembershipIPC       = modAdvapi32WinSvc.NewProc("CheckTokenMembership")
	procCreateWellKnownSidIPC         = modAdvapi32WinSvc.NewProc("CreateWellKnownSid")
	procGetSecurityInfoIPC            = modAdvapi32WinSvc.NewProc("GetSecurityInfo")
	procConvertSDDLToSDWIPC           = modAdvapi32WinSvc.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	procConvertSidToStrWIPC           = modAdvapi32WinSvc.NewProc("ConvertSidToStringSidW")
)

const (
	ipcPipeAccessDuplex          = 0x00000003
	ipcFileFlagFirstPipeInstance = 0x00080000
	ipcPipeTypeMessage           = 0x00000004
	ipcPipeReadmodeMessage       = 0x00000002
	ipcPipeWait                  = 0x00000000
	ipcPipeRejectRemoteClients   = 0x00000008
	ipcPipeUnlimitedInstances    = 255
	ipcErrPipeConnected          = syscall.Errno(535)
	ipcErrBrokenPipe             = syscall.Errno(109)
	ipcSecuritySQOSPresent       = 0x00100000
	ipcSecurityIdentification    = 0x00010000
	ipcSEKernelObject            = 6
	ipcOwnerSecurityInformation  = 0x00000001
	ipcSDDLRevision1             = 1
	ipcTokenQuery                = 0x0008
	ipcWinBuiltinAdminsSid       = 26
	ipcWinLocalSystemSid         = 22
	ipcReadControl               = 0x00020000
)

type ipcSecurityAttributes struct {
	Length             uint32
	SecurityDescriptor uintptr
	InheritHandle      uint32
}

// WindowsServicePipeServer hosts \\.\pipe\hs-prx-system-svc for the Windows System Service.
type WindowsServicePipeServer struct {
	provider func(clientIsAdmin bool) WindowsServicePipeInfo
	closed   atomic.Bool
	wg       sync.WaitGroup
	pipeName *uint16
	sddl     string
}

func windowsServicePipeSDDL() string {
	// SYSTEM + Administrators get Full Control; Interactive Users (IU) get Generic Read/Write
	// (connect + message I/O ONLY, explicitly NO FILE_CREATE_PIPE_INSTANCE / WRITE_DAC).
	if sid, _, _, err := syscall.LookupSID("", WindowsServiceVirtualAccount); err == nil {
		if sidStr, serr := sid.String(); serr == nil && strings.HasPrefix(sidStr, "S-1-5-80-") {
			return fmt.Sprintf("D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GA;;;%s)(A;;GRGW;;;IU)", sidStr)
		}
	}
	return "D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GRGW;;;IU)"
}

// StartWindowsServicePipeServer creates the first-instance hardened Named Pipe and serves
// discovery requests in a background goroutine. Fails if another process already squatted the pipe.
func StartWindowsServicePipeServer(provider func(clientIsAdmin bool) WindowsServicePipeInfo) (*WindowsServicePipeServer, error) {
	if provider == nil {
		return nil, errors.New("nil pipe provider")
	}
	namePtr, err := syscall.UTF16PtrFromString(WindowsSystemServicePipeName)
	if err != nil {
		return nil, err
	}
	sddl := windowsServicePipeSDDL()
	firstPipe, err := createHardenedPipeInstance(namePtr, sddl, true)
	if err != nil {
		return nil, fmt.Errorf("创建系统服务安全命名管道失败（可能已被其他进程占用）：%w", err)
	}
	srv := &WindowsServicePipeServer{
		provider: provider,
		pipeName: namePtr,
		sddl:     sddl,
	}
	srv.wg.Add(1)
	go srv.acceptLoop(firstPipe)
	return srv, nil
}

func (s *WindowsServicePipeServer) Close() error {
	if s == nil {
		return nil
	}
	if !s.closed.CompareAndSwap(false, true) {
		return nil
	}
	// Wake any blocking ConnectNamedPipe by dialing once briefly.
	if h, err := syscall.CreateFile(
		s.pipeName,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		0,
		nil,
		syscall.OPEN_EXISTING,
		ipcSecuritySQOSPresent|ipcSecurityIdentification,
		0,
	); err == nil {
		_ = syscall.CloseHandle(h)
	}
	s.wg.Wait()
	return nil
}

func createHardenedPipeInstance(namePtr *uint16, sddl string, firstInstance bool) (syscall.Handle, error) {
	sddlPtr, err := syscall.UTF16PtrFromString(sddl)
	if err != nil {
		return syscall.InvalidHandle, err
	}
	var sd uintptr
	r1, _, e1 := procConvertSDDLToSDWIPC.Call(
		uintptr(unsafe.Pointer(sddlPtr)),
		ipcSDDLRevision1,
		uintptr(unsafe.Pointer(&sd)),
		0,
	)
	runtime.KeepAlive(sddlPtr)
	if r1 == 0 {
		return syscall.InvalidHandle, e1
	}
	defer procLocalFreeIPC.Call(sd)

	sa := ipcSecurityAttributes{
		Length:             uint32(unsafe.Sizeof(ipcSecurityAttributes{})),
		SecurityDescriptor: sd,
	}
	openMode := uint32(ipcPipeAccessDuplex)
	if firstInstance {
		openMode |= ipcFileFlagFirstPipeInstance
	}
	pipeMode := uint32(ipcPipeTypeMessage | ipcPipeReadmodeMessage | ipcPipeWait | ipcPipeRejectRemoteClients)

	h, _, e2 := procCreateNamedPipeWIPC.Call(
		uintptr(unsafe.Pointer(namePtr)),
		uintptr(openMode),
		uintptr(pipeMode),
		ipcPipeUnlimitedInstances,
		MaxPipeMessageBytes,
		MaxPipeMessageBytes,
		1000,
		uintptr(unsafe.Pointer(&sa)),
	)
	runtime.KeepAlive(&sa)
	if syscall.Handle(h) == syscall.InvalidHandle {
		return syscall.InvalidHandle, e2
	}
	return syscall.Handle(h), nil
}

func (s *WindowsServicePipeServer) acceptLoop(initial syscall.Handle) {
	defer s.wg.Done()
	pipeH := initial
	for {
		if s.closed.Load() {
			if pipeH != syscall.InvalidHandle {
				_ = syscall.CloseHandle(pipeH)
			}
			return
		}
		if pipeH == syscall.InvalidHandle {
			var err error
			pipeH, err = createHardenedPipeInstance(s.pipeName, s.sddl, false)
			if err != nil {
				return
			}
		}
		r1, _, e1 := procConnectNamedPipeIPC.Call(uintptr(pipeH), 0)
		connected := r1 != 0 || e1 == ipcErrPipeConnected
		if !connected || s.closed.Load() {
			_ = syscall.CloseHandle(pipeH)
			pipeH = syscall.InvalidHandle
			if s.closed.Load() {
				return
			}
			continue
		}
		s.handleClient(pipeH)
		_, _, _ = procDisconnectNamedPipeIPC.Call(uintptr(pipeH))
		_ = syscall.CloseHandle(pipeH)
		pipeH = syscall.InvalidHandle
	}
}

func (s *WindowsServicePipeServer) handleClient(pipeH syscall.Handle) {
	buf := make([]byte, MaxPipeMessageBytes)
	var n uint32
	if err := syscall.ReadFile(pipeH, buf, &n, nil); err != nil || n == 0 {
		return
	}
	clientIsAdmin := isPipeClientAdminOrSystem(pipeH)
	resp, err := BuildWindowsServicePipeResponse(buf[:n], clientIsAdmin, s.provider)
	if err != nil {
		return
	}
	var written uint32
	_ = syscall.WriteFile(pipeH, resp, &written, nil)
}

// isPipeClientAdminOrSystem checks the connected pipe client's token on a locked OS thread via
// ImpersonateNamedPipeClient -> OpenThreadToken -> CheckTokenMembership -> RevertToSelf.
func isPipeClientAdminOrSystem(pipeH syscall.Handle) bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	r1, _, _ := procImpersonateNamedPipeClientIPC.Call(uintptr(pipeH))
	if r1 == 0 {
		return false
	}
	defer procRevertToSelfIPC.Call()

	var tok syscall.Handle
	// GetCurrentThread() pseudo-handle is ^uintptr(1) (-2).
	curThread := ^uintptr(1)
	r2, _, _ := procOpenThreadTokenIPC.Call(curThread, ipcTokenQuery, 1 /* OpenAsSelf=TRUE */, uintptr(unsafe.Pointer(&tok)))
	if r2 == 0 {
		return false
	}
	defer syscall.CloseHandle(tok)

	return tokenHasWellKnownSid(tok, ipcWinBuiltinAdminsSid) || tokenHasWellKnownSid(tok, ipcWinLocalSystemSid)
}

func tokenHasWellKnownSid(tok syscall.Handle, wellKnownType uint32) bool {
	var sidBuf [68]byte
	sidSize := uint32(len(sidBuf))
	r1, _, _ := procCreateWellKnownSidIPC.Call(
		uintptr(wellKnownType),
		0,
		uintptr(unsafe.Pointer(&sidBuf[0])),
		uintptr(unsafe.Pointer(&sidSize)),
	)
	if r1 == 0 {
		return false
	}
	var isMember int32
	r2, _, _ := procCheckTokenMembershipIPC.Call(
		uintptr(tok),
		uintptr(unsafe.Pointer(&sidBuf[0])),
		uintptr(unsafe.Pointer(&isMember)),
	)
	runtime.KeepAlive(&sidBuf)
	return r2 != 0 && isMember != 0
}

// QueryWindowsSystemServicePipe connects to \\.\pipe\hs-prx-system-svc with SECURITY_IDENTIFICATION
// (so the server can NEVER impersonate our token), verifies the pipe's kernel owner SID is strictly
// SYSTEM / Administrators / NT SERVICE\HS-PRX (defeating local pipe squatting), and returns live
// discovery info for desktop attach mode.
func QueryWindowsSystemServicePipe() (WindowsServicePipeInfo, error) {
	namePtr, err := syscall.UTF16PtrFromString(WindowsSystemServicePipeName)
	if err != nil {
		return WindowsServicePipeInfo{}, err
	}
	_, _, _ = procWaitNamedPipeWIPC.Call(uintptr(unsafe.Pointer(namePtr)), 800)
	h, err := syscall.CreateFile(
		namePtr,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE|ipcReadControl,
		0,
		nil,
		syscall.OPEN_EXISTING,
		ipcSecuritySQOSPresent|ipcSecurityIdentification,
		0,
	)
	runtime.KeepAlive(namePtr)
	if err != nil {
		return WindowsServicePipeInfo{}, err
	}
	defer syscall.CloseHandle(h)

	if err := verifyPipeOwnerTrusted(h); err != nil {
		return WindowsServicePipeInfo{}, err
	}

	reqBytes, _ := json.Marshal(WindowsServicePipeRequest{Action: "discover"})
	var written uint32
	if err := syscall.WriteFile(h, reqBytes, &written, nil); err != nil {
		return WindowsServicePipeInfo{}, err
	}
	buf := make([]byte, MaxPipeMessageBytes)
	var n uint32
	if err := syscall.ReadFile(h, buf, &n, nil); err != nil && !errors.Is(err, ipcErrBrokenPipe) {
		return WindowsServicePipeInfo{}, err
	}
	if n == 0 {
		return WindowsServicePipeInfo{}, errors.New("empty response from Windows service pipe")
	}
	var info WindowsServicePipeInfo
	if err := json.Unmarshal(buf[:n], &info); err != nil {
		return WindowsServicePipeInfo{}, err
	}
	if !info.OK {
		return WindowsServicePipeInfo{}, fmt.Errorf("Windows service pipe error: %s", info.Error)
	}
	return info, nil
}

func verifyPipeOwnerTrusted(h syscall.Handle) error {
	var ownerSID uintptr
	var sd uintptr
	r1, _, _ := procGetSecurityInfoIPC.Call(
		uintptr(h),
		ipcSEKernelObject,
		ipcOwnerSecurityInformation,
		uintptr(unsafe.Pointer(&ownerSID)),
		0,
		0,
		0,
		uintptr(unsafe.Pointer(&sd)),
	)
	if r1 != 0 {
		return fmt.Errorf("校验系统服务命名管道所有者失败：%w", syscall.Errno(r1))
	}
	if sd != 0 {
		defer procLocalFreeIPC.Call(sd)
	}
	if ownerSID == 0 {
		return errors.New("系统服务命名管道缺少所有者 SID，已拒绝连接")
	}
	var strPtr *uint16
	r2, _, e2 := procConvertSidToStrWIPC.Call(ownerSID, uintptr(unsafe.Pointer(&strPtr)))
	if r2 == 0 || strPtr == nil {
		return fmt.Errorf("解析命名管道所有者 SID 失败：%w", e2)
	}
	defer procLocalFreeIPC.Call(uintptr(unsafe.Pointer(strPtr)))
	ownerStr := syscall.UTF16ToString((*[256]uint16)(unsafe.Pointer(strPtr))[:])

	serviceSID := ""
	if sid, _, _, err := syscall.LookupSID("", WindowsServiceVirtualAccount); err == nil {
		if s, serr := sid.String(); serr == nil {
			serviceSID = s
		}
	}
	if !IsTrustedWindowsServiceOwnerSID(ownerStr, serviceSID) {
		return fmt.Errorf("安全拒绝：命名管道所有者 %s 非可信系统服务账号，疑似本地管道劫持", ownerStr)
	}
	return nil
}

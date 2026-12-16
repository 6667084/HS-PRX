//go:build windows

package singbox

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

var (
	modKernel32                          = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW                 = modKernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject          = modKernel32.NewProc("SetInformationJobObject")
	procTerminateJobObject               = modKernel32.NewProc("TerminateJobObject")
	procInitializeProcThreadAttrList     = modKernel32.NewProc("InitializeProcThreadAttributeList")
	procUpdateProcThreadAttribute        = modKernel32.NewProc("UpdateProcThreadAttribute")
	procDeleteProcThreadAttributeList    = modKernel32.NewProc("DeleteProcThreadAttributeList")
	procCreateProcessW                   = modKernel32.NewProc("CreateProcessW")
	procSetHandleInformation             = modKernel32.NewProc("SetHandleInformation")
)

const (
	createNoWindow            = 0x08000000
	extendedStartupInfoFlag   = 0x00080000
	createUnicodeEnvironment  = 0x00000400
	startfUseStdHandles       = 0x00000100
	handleFlagInherit         = 0x00000001
	jobObjectExtLimitInfo     = 9
	jobObjectLimitKillOnClose = 0x00002000

	// PROC_THREAD_ATTRIBUTE_HANDLE_LIST = 0x00020002
	procThreadAttrHandleList = 0x00020002
	// PROC_THREAD_ATTRIBUTE_JOB_LIST = 0x0002000D (Windows 10+ atomic job assignment on CreateProcessW)
	procThreadAttrJobList = 0x0002000D
)

type jobObjectBasicLimitInformation struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type ioCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

type jobObjectExtendedLimitInformation struct {
	BasicLimitInformation jobObjectBasicLimitInformation
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

type startupInfoEx struct {
	StartupInfo   syscall.StartupInfo
	AttributeList unsafe.Pointer
}

type coreProcess struct {
	mu      sync.Mutex
	pid     int
	procH   syscall.Handle
	threadH syscall.Handle
	jobH    syscall.Handle
	closed  bool
}

func configureShortCommand(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}

func createKillOnCloseJob() (syscall.Handle, error) {
	r1, _, e1 := procCreateJobObjectW.Call(0, 0)
	if r1 == 0 {
		return 0, fmt.Errorf("CreateJobObjectW: %w", e1)
	}
	job := syscall.Handle(r1)
	var info jobObjectExtendedLimitInformation
	info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnClose
	r2, _, e2 := procSetInformationJobObject.Call(
		uintptr(job),
		jobObjectExtLimitInfo,
		uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info),
	)
	if r2 == 0 {
		_ = syscall.CloseHandle(job)
		return 0, fmt.Errorf("SetInformationJobObject: %w", e2)
	}
	return job, nil
}

func startCoreProcess(binPath string, args ...string) (*coreProcess, io.ReadCloser, io.ReadCloser, error) {
	jobH, err := createKillOnCloseJob()
	if err != nil {
		return nil, nil, nil, err
	}
	cleanupJob := true
	defer func() {
		if cleanupJob {
			_ = syscall.CloseHandle(jobH)
		}
	}()

	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		return nil, nil, nil, err
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		return nil, nil, nil, err
	}
	cleanupPipes := true
	defer func() {
		if cleanupPipes {
			_ = stdoutR.Close()
			_ = stderrR.Close()
		}
		_ = stdoutW.Close()
		_ = stderrW.Close()
	}()

	// Mark ONLY the two pipe write ends inheritable so no unrelated handles leak into hs-prx-core.exe.
	for _, h := range []uintptr{stdoutW.Fd(), stderrW.Fd()} {
		r1, _, e1 := procSetHandleInformation.Call(h, handleFlagInherit, handleFlagInherit)
		if r1 == 0 {
			return nil, nil, nil, fmt.Errorf("SetHandleInformation: %w", e1)
		}
	}

	// Build PROC_THREAD_ATTRIBUTE_LIST with both HANDLE_LIST and JOB_LIST so the core process is
	// atomically placed into the kill-on-close Job Object before its first instruction executes.
	var attrSize uintptr
	_, _, _ = procInitializeProcThreadAttrList.Call(0, 2, 0, uintptr(unsafe.Pointer(&attrSize)))
	if attrSize == 0 {
		return nil, nil, nil, fmt.Errorf("InitializeProcThreadAttributeList returned zero size")
	}
	attrBuf := make([]byte, attrSize)
	attrPtr := unsafe.Pointer(&attrBuf[0])
	r1, _, e1 := procInitializeProcThreadAttrList.Call(uintptr(attrPtr), 2, 0, uintptr(unsafe.Pointer(&attrSize)))
	if r1 == 0 {
		return nil, nil, nil, fmt.Errorf("InitializeProcThreadAttributeList: %w", e1)
	}
	defer procDeleteProcThreadAttributeList.Call(uintptr(attrPtr))

	inheritHandles := []syscall.Handle{syscall.Handle(stdoutW.Fd()), syscall.Handle(stderrW.Fd())}
	r1, _, e1 = procUpdateProcThreadAttribute.Call(
		uintptr(attrPtr),
		0,
		procThreadAttrHandleList,
		uintptr(unsafe.Pointer(&inheritHandles[0])),
		uintptr(len(inheritHandles))*unsafe.Sizeof(inheritHandles[0]),
		0,
		0,
	)
	if r1 == 0 {
		return nil, nil, nil, fmt.Errorf("UpdateProcThreadAttribute(HANDLE_LIST): %w", e1)
	}

	jobList := []syscall.Handle{jobH}
	r1, _, e1 = procUpdateProcThreadAttribute.Call(
		uintptr(attrPtr),
		0,
		procThreadAttrJobList,
		uintptr(unsafe.Pointer(&jobList[0])),
		unsafe.Sizeof(jobList[0]),
		0,
		0,
	)
	if r1 == 0 {
		return nil, nil, nil, fmt.Errorf("UpdateProcThreadAttribute(JOB_LIST): %w", e1)
	}

	cmdLineStr := buildWindowsCmdLine(binPath, args...)
	appPtr, err := syscall.UTF16PtrFromString(binPath)
	if err != nil {
		return nil, nil, nil, err
	}
	cmdLinePtr, err := syscall.UTF16PtrFromString(cmdLineStr)
	if err != nil {
		return nil, nil, nil, err
	}

	var si startupInfoEx
	si.StartupInfo.Cb = uint32(unsafe.Sizeof(si))
	si.StartupInfo.Flags = startfUseStdHandles
	si.StartupInfo.StdOutput = syscall.Handle(stdoutW.Fd())
	si.StartupInfo.StdErr = syscall.Handle(stderrW.Fd())
	si.AttributeList = attrPtr

	var pi syscall.ProcessInformation
	flags := uint32(extendedStartupInfoFlag | createNoWindow | createUnicodeEnvironment)
	r1, _, e1 = procCreateProcessW.Call(
		uintptr(unsafe.Pointer(appPtr)),
		uintptr(unsafe.Pointer(cmdLinePtr)),
		0,
		0,
		1, // bInheritHandles = TRUE (scoped strictly to PROC_THREAD_ATTRIBUTE_HANDLE_LIST)
		uintptr(flags),
		0,
		0,
		uintptr(unsafe.Pointer(&si)),
		uintptr(unsafe.Pointer(&pi)),
	)
	runtime.KeepAlive(inheritHandles)
	runtime.KeepAlive(jobList)
	runtime.KeepAlive(attrBuf)
	if r1 == 0 {
		return nil, nil, nil, fmt.Errorf("CreateProcessW(%s): %w", binPath, e1)
	}

	cleanupJob = false
	cleanupPipes = false
	return &coreProcess{
		pid:     int(pi.ProcessId),
		procH:   pi.Process,
		threadH: pi.Thread,
		jobH:    jobH,
	}, stdoutR, stderrR, nil
}

func buildWindowsCmdLine(binPath string, args ...string) string {
	all := make([]string, 0, 1+len(args))
	all = append(all, syscall.EscapeArg(binPath))
	for _, a := range args {
		all = append(all, syscall.EscapeArg(a))
	}
	out := all[0]
	for _, a := range all[1:] {
		out += " " + a
	}
	return out
}

func (p *coreProcess) PID() int {
	if p == nil {
		return 0
	}
	return p.pid
}

func (p *coreProcess) Wait() error {
	if p == nil || p.procH == 0 {
		return nil
	}
	ev, err := syscall.WaitForSingleObject(p.procH, syscall.INFINITE)
	if err != nil {
		return err
	}
	if ev != syscall.WAIT_OBJECT_0 {
		return fmt.Errorf("WaitForSingleObject returned %d", ev)
	}
	var code uint32
	if err := syscall.GetExitCodeProcess(p.procH, &code); err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("exit status %d", code)
	}
	return nil
}

// TerminateGraceful on Windows terminates the kill-on-close Job Object cleanly.
// Because hs-prx-core runs with CREATE_NO_WINDOW (no console handle), CTRL_BREAK_EVENT cannot be
// delivered; closing the job guarantees zero orphan processes and triggers immediate Wintun/WFP
// dynamic session cleanup by the Windows kernel.
func (p *coreProcess) TerminateGraceful() {
	p.TerminateForce()
}

func (p *coreProcess) TerminateForce() {
	if p == nil {
		return
	}
	p.mu.Lock()
	job := p.jobH
	p.mu.Unlock()
	if job != 0 {
		_, _, _ = procTerminateJobObject.Call(uintptr(job), 0)
	}
}

func (p *coreProcess) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.closed = true
	if p.threadH != 0 {
		_ = syscall.CloseHandle(p.threadH)
		p.threadH = 0
	}
	if p.procH != 0 {
		_ = syscall.CloseHandle(p.procH)
		p.procH = 0
	}
	if p.jobH != 0 {
		_ = syscall.CloseHandle(p.jobH)
		p.jobH = 0
	}
}

// reapPIDFile on Windows removes any stale PID marker left by an abrupt crash.
// It intentionally never kills an unverified bare PID because Windows reuses PIDs aggressively
// and Job Objects with JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE already guarantee orphan cleanup.
func reapPIDFile(pidFile, _ string) {
	_ = os.Remove(pidFile)
}

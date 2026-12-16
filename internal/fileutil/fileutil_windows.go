//go:build windows

package fileutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modAdvapi32 = syscall.NewLazyDLL("advapi32.dll")

	procLockFileEx                           = modKernel32.NewProc("LockFileEx")
	procUnlockFileEx                         = modKernel32.NewProc("UnlockFileEx")
	procMoveFileExW                          = modKernel32.NewProc("MoveFileExW")
	procGetFileInformationByHandle           = modKernel32.NewProc("GetFileInformationByHandle")
	procCreateDirectoryW                     = modKernel32.NewProc("CreateDirectoryW")
	procLocalFree                            = modKernel32.NewProc("LocalFree")
	procConvertStringSecurityDescriptorToSDW = modAdvapi32.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	procSetNamedSecurityInfoW                = modAdvapi32.NewProc("SetNamedSecurityInfoW")
	procGetNamedSecurityInfoW                = modAdvapi32.NewProc("GetNamedSecurityInfoW")
	procGetSecurityDescriptorDacl            = modAdvapi32.NewProc("GetSecurityDescriptorDacl")
	procGetAclInformation                    = modAdvapi32.NewProc("GetAclInformation")
	procGetAce                               = modAdvapi32.NewProc("GetAce")
	procConvertSidToStringSidW               = modAdvapi32.NewProc("ConvertSidToStringSidW")
	procGetTokenInformation                  = modAdvapi32.NewProc("GetTokenInformation")
)

const (
	lockfileFailImmediately = 0x00000001
	lockfileExclusiveLock   = 0x00000002

	// Sentinel high byte offset for OS file locking on Windows.
	// Windows file locks are mandatory; locking byte 0x7FFF0000 (len 1) instead of offset 0
	// ensures ReadDesktopLockPID and readers of small PID lockfiles are never blocked by
	// ERROR_LOCK_VIOLATION while still providing strict cross-process mutual exclusion.
	lockSentinelOffsetLow  = 0x7FFF0000
	lockSentinelOffsetHigh = 0

	movefileReplaceExisting = 0x00000001
	movefileWriteThrough    = 0x00000008

	errLockViolation    syscall.Errno = 33
	errSharingViolation syscall.Errno = 32
	errAccessDenied     syscall.Errno = 5
	errAlreadyExists    syscall.Errno = 183

	sddlRevision1 = 1

	seFileObject                  = 1
	daclSecurityInformation       = 0x00000004
	protectedDaclSecurityInfo     = 0x80000000
	aclSizeInformation            = 2
	accessAllowedAceType          = 0
	fileGenericWriteMask   uint32 = 0x40000000 | 0x00000002 | 0x00000004 | 0x00000010 | 0x00000100 | 0x00010000 | 0x00040000 | 0x00080000 | 0x10000000
)

type securityAttributes struct {
	Length             uint32
	SecurityDescriptor uintptr
	InheritHandle      uint32
}

type aclSizeInfo struct {
	AceCount      uint32
	AclBytesInUse uint32
	AclBytesFree  uint32
}

type aceHeader struct {
	AceType  byte
	AceFlags byte
	AceSize  uint16
}

type accessAllowedAce struct {
	Header   aceHeader
	Mask     uint32
	SidStart uint32
}

func setPrivateFileMode(_ *os.File, _ os.FileMode) error {
	// Windows NTFS permissions are inherited from the private parent directory DACL created
	// by MkdirAllPrivate / EnsureSystemPrivateDir.
	return nil
}

func isTransientWinFS(err error) bool {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno == errSharingViolation || errno == errAccessDenied || errno == errLockViolation
	}
	return false
}

func replaceFileAtomic(src, dst string) error {
	srcPtr, err := syscall.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	dstPtr, err := syscall.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	delays := []time.Duration{
		15 * time.Millisecond,
		35 * time.Millisecond,
		60 * time.Millisecond,
		80 * time.Millisecond,
		100 * time.Millisecond,
	}
	var lastErr error
	for attempt := 0; attempt <= len(delays); attempt++ {
		r1, _, e1 := procMoveFileExW.Call(
			uintptr(unsafe.Pointer(srcPtr)),
			uintptr(unsafe.Pointer(dstPtr)),
			uintptr(movefileReplaceExisting|movefileWriteThrough),
		)
		if r1 != 0 {
			return nil
		}
		lastErr = e1
		if !isTransientWinFS(lastErr) || attempt == len(delays) {
			break
		}
		time.Sleep(delays[attempt])
	}
	return lastErr
}

func syncDirBestEffort(_ string) {
	// Windows does not allow FlushFileBuffers on directory handles without SeBackupPrivilege;
	// MOVEFILE_WRITE_THROUGH already flushes the rename metadata.
}

// LockFile acquires a shared or exclusive mandatory byte-range lock on the sentinel high offset.
func LockFile(f *os.File, exclusive, nonBlocking bool) error {
	if f == nil {
		return errors.New("nil file")
	}
	var flags uint32
	if exclusive {
		flags |= lockfileExclusiveLock
	}
	if nonBlocking {
		flags |= lockfileFailImmediately
	}
	var ov syscall.Overlapped
	ov.Offset = lockSentinelOffsetLow
	ov.OffsetHigh = lockSentinelOffsetHigh
	r1, _, e1 := procLockFileEx.Call(
		f.Fd(),
		uintptr(flags),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&ov)),
	)
	if r1 == 0 {
		if e1 == errLockViolation {
			return ErrWouldBlock
		}
		return e1
	}
	return nil
}

// UnlockFile releases the sentinel byte-range lock on f.
func UnlockFile(f *os.File) error {
	if f == nil {
		return nil
	}
	var ov syscall.Overlapped
	ov.Offset = lockSentinelOffsetLow
	ov.OffsetHigh = lockSentinelOffsetHigh
	r1, _, e1 := procUnlockFileEx.Call(
		f.Fd(),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&ov)),
	)
	if r1 == 0 {
		return e1
	}
	return nil
}

// CurrentUserSIDString returns the SDDL string SID of the current process token user (e.g. "S-1-5-21-...").
func CurrentUserSIDString() (string, error) {
	tok, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return "", err
	}
	defer tok.Close()
	tu, err := tok.GetTokenUser()
	if err != nil {
		return "", err
	}
	return tu.User.Sid.String()
}

// privateUserSDDL returns a protected DACL granting full control only to SYSTEM,
// Builtin Administrators, and the current user SID (falling back to Owner Rights / Creator Owner).
func privateUserSDDL() string {
	if sid, err := CurrentUserSIDString(); err == nil && strings.HasPrefix(sid, "S-1-") {
		return fmt.Sprintf("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;%s)", sid)
	}
	return "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;CO)"
}

// systemServiceSDDL returns a protected DACL granting full control to SYSTEM, Builtin Administrators,
// and optionally the virtual service account NT SERVICE\HS-PRX (Users get zero access).
func systemServiceSDDL() string {
	// S-1-5-80-2913264551-1906964123-... varies by service name; look up NT SERVICE\HS-PRX SID dynamically if present.
	if sid, err := lookupAccountSIDString(`NT SERVICE\HS-PRX`); err == nil && strings.HasPrefix(sid, "S-1-") {
		return fmt.Sprintf("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;%s)", sid)
	}
	return "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
}

func lookupAccountSIDString(account string) (string, error) {
	sid, _, _, err := syscall.LookupSID("", account)
	if err != nil {
		return "", err
	}
	return sid.String()
}

func applySDDLToDir(dir, sddl string) error {
	sddlPtr, err := syscall.UTF16PtrFromString(sddl)
	if err != nil {
		return err
	}
	var sd uintptr
	r1, _, e1 := procConvertStringSecurityDescriptorToSDW.Call(
		uintptr(unsafe.Pointer(sddlPtr)),
		sddlRevision1,
		uintptr(unsafe.Pointer(&sd)),
		0,
	)
	if r1 == 0 {
		return fmt.Errorf("convert SDDL: %w", e1)
	}
	defer procLocalFree.Call(sd)

	var daclPresent int32
	var dacl uintptr
	var daclDefaulted int32
	r1, _, e1 = procGetSecurityDescriptorDacl.Call(
		sd,
		uintptr(unsafe.Pointer(&daclPresent)),
		uintptr(unsafe.Pointer(&dacl)),
		uintptr(unsafe.Pointer(&daclDefaulted)),
	)
	if r1 == 0 || daclPresent == 0 {
		return fmt.Errorf("extract DACL: %w", e1)
	}
	dirPtr, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	r2, _, _ := procSetNamedSecurityInfoW.Call(
		uintptr(unsafe.Pointer(dirPtr)),
		seFileObject,
		daclSecurityInformation|protectedDaclSecurityInfo,
		0,
		0,
		dacl,
		0,
	)
	if r2 != 0 {
		return syscall.Errno(r2)
	}
	return nil
}

func createDirWithSDDL(dir, sddl string) error {
	clean := filepath.Clean(dir)
	if info, err := os.Stat(clean); err == nil && info.IsDir() {
		return applySDDLToDir(clean, sddl)
	}
	// Ensure parent directories exist first without overwriting OS parent ACLs.
	parent := filepath.Dir(clean)
	if parent != "" && parent != clean {
		if err := os.MkdirAll(parent, 0o700); err != nil {
			return err
		}
	}
	sddlPtr, err := syscall.UTF16PtrFromString(sddl)
	if err != nil {
		return err
	}
	var sd uintptr
	r1, _, e1 := procConvertStringSecurityDescriptorToSDW.Call(
		uintptr(unsafe.Pointer(sddlPtr)),
		sddlRevision1,
		uintptr(unsafe.Pointer(&sd)),
		0,
	)
	if r1 == 0 {
		return fmt.Errorf("convert SDDL: %w", e1)
	}
	defer procLocalFree.Call(sd)

	sa := securityAttributes{
		Length:             uint32(unsafe.Sizeof(securityAttributes{})),
		SecurityDescriptor: sd,
	}
	dirPtr, err := syscall.UTF16PtrFromString(clean)
	if err != nil {
		return err
	}
	r1, _, e1 = procCreateDirectoryW.Call(
		uintptr(unsafe.Pointer(dirPtr)),
		uintptr(unsafe.Pointer(&sa)),
	)
	if r1 == 0 {
		if e1 == errAlreadyExists {
			return applySDDLToDir(clean, sddl)
		}
		return e1
	}
	return nil
}

// MkdirAllPrivate creates dir with a protected DACL restricting access to SYSTEM,
// Administrators, and the current user SID right at creation time.
func MkdirAllPrivate(dir string, _ os.FileMode) error {
	return createDirWithSDDL(dir, privateUserSDDL())
}

// EnsureSystemPrivateDir creates or tightens a system-level directory (such as %ProgramData%\HS-PRX)
// so only SYSTEM, Administrators, and NT SERVICE\HS-PRX have access (zero access for standard Users).
func EnsureSystemPrivateDir(dir string) error {
	return createDirWithSDDL(dir, systemServiceSDDL())
}

// IsDirWritableByNonAdmins inspects the NTFS DACL on dir and returns true if any non-privileged
// SID (Users, Authenticated Users, Everyone, or any domain/local user SID outside SYSTEM/Admins/TrustedInstaller)
// has write/modify/take-ownership permissions.
func IsDirWritableByNonAdmins(dir string) (bool, error) {
	dirPtr, err := syscall.UTF16PtrFromString(filepath.Clean(dir))
	if err != nil {
		return true, err
	}
	var dacl uintptr
	var sd uintptr
	r1, _, _ := procGetNamedSecurityInfoW.Call(
		uintptr(unsafe.Pointer(dirPtr)),
		seFileObject,
		daclSecurityInformation,
		0,
		0,
		uintptr(unsafe.Pointer(&dacl)),
		0,
		uintptr(unsafe.Pointer(&sd)),
	)
	if r1 != 0 {
		return true, syscall.Errno(r1)
	}
	if sd != 0 {
		defer procLocalFree.Call(sd)
	}
	if dacl == 0 {
		// Null DACL grants Everyone full access.
		return true, nil
	}
	var sizeInfo aclSizeInfo
	ok, _, e1 := procGetAclInformation.Call(
		dacl,
		uintptr(unsafe.Pointer(&sizeInfo)),
		unsafe.Sizeof(sizeInfo),
		aclSizeInformation,
	)
	if ok == 0 {
		return true, e1
	}
	for i := uint32(0); i < sizeInfo.AceCount; i++ {
		var acePtr unsafe.Pointer
		ok, _, e1 := procGetAce.Call(dacl, uintptr(i), uintptr(unsafe.Pointer(&acePtr)))
		if ok == 0 || acePtr == nil {
			return true, e1
		}
		hdr := (*aceHeader)(acePtr)
		if hdr.AceType != accessAllowedAceType {
			continue
		}
		ace := (*accessAllowedAce)(acePtr)
		if ace.Mask&fileGenericWriteMask == 0 {
			continue
		}
		sidPtr := uintptr(unsafe.Pointer(&ace.SidStart))
		sidStr, err := sidPtrToString(sidPtr)
		if err != nil {
			return true, nil
		}
		if !isPrivilegedAdminSID(sidStr) {
			return true, nil
		}
	}
	return false, nil
}

func sidPtrToString(sid uintptr) (string, error) {
	var strPtr *uint16
	r1, _, e1 := procConvertSidToStringSidW.Call(sid, uintptr(unsafe.Pointer(&strPtr)))
	if r1 == 0 || strPtr == nil {
		return "", e1
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(strPtr)))
	return syscall.UTF16ToString((*[256]uint16)(unsafe.Pointer(strPtr))[:]), nil
}

func isPrivilegedAdminSID(sid string) bool {
	switch sid {
	case "S-1-5-18", // LocalSystem
		"S-1-5-32-544", // Builtin Administrators
		"S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464": // NT SERVICE\TrustedInstaller
		return true
	}
	return false
}

// FileIdentity returns the Windows volume serial + 64-bit file index via GetFileInformationByHandle.
func FileIdentity(path string) (FileID, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return FileID{}, err
	}
	h, err := syscall.CreateFile(
		p,
		0, // metadata-only query works even when executable is running
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil,
		syscall.OPEN_EXISTING,
		syscall.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return FileID{}, err
	}
	defer syscall.CloseHandle(h)

	var fi syscall.ByHandleFileInformation
	r1, _, e1 := procGetFileInformationByHandle.Call(uintptr(h), uintptr(unsafe.Pointer(&fi)))
	if r1 == 0 {
		return FileID{}, e1
	}
	size := int64(uint64(fi.FileSizeHigh)<<32 | uint64(fi.FileSizeLow))
	modNano := fi.LastWriteTime.Nanoseconds()
	return FileID{
		Dev:     uint64(fi.VolumeSerialNumber),
		InoHigh: uint64(fi.FileIndexHigh),
		InoLow:  uint64(fi.FileIndexLow),
		Size:    size,
		ModNano: modNano,
	}, nil
}

//go:build windows

package sysproxy

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

const (
	regInternetSettingsPath = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

	hkeyCurrentUser = syscall.Handle(0x80000001)
	keyQueryValue   = 0x0001
	keySetValue     = 0x0002

	regSZ    = 1
	regDWORD = 4

	internetOptionSettingsChanged = 39
	internetOptionRefresh         = 37

	errFileNotFound syscall.Errno = 2
)

var (
	modAdvapi32           = syscall.NewLazyDLL("advapi32.dll")
	modWininet            = syscall.NewLazyDLL("wininet.dll")
	procRegSetValueExW    = modAdvapi32.NewProc("RegSetValueExW")
	procRegDeleteValueW   = modAdvapi32.NewProc("RegDeleteValueW")
	procInternetSetOption = modWininet.NewProc("InternetSetOptionW")
)

type wininetBackend struct{}

func defaultBackend() backend { return wininetBackend{} }

func (wininetBackend) Supported() bool { return true }

func (wininetBackend) Read() (osProxyState, error) {
	pathPtr, err := syscall.UTF16PtrFromString(regInternetSettingsPath)
	if err != nil {
		return osProxyState{}, err
	}
	var h syscall.Handle
	if err := syscall.RegOpenKeyEx(hkeyCurrentUser, pathPtr, 0, keyQueryValue, &h); err != nil {
		return osProxyState{}, fmt.Errorf("RegOpenKeyEx: %w", err)
	}
	defer syscall.RegCloseKey(h)

	var st osProxyState
	v, ok, err := regReadDWORD(h, "ProxyEnable")
	if err != nil {
		return osProxyState{}, fmt.Errorf("读取 ProxyEnable 失败：%w", err)
	}
	if ok {
		st.ProxyEnable = v
	}
	srv, ok, err := regReadString(h, "ProxyServer")
	if err != nil {
		return osProxyState{}, fmt.Errorf("读取 ProxyServer 失败：%w", err)
	}
	if ok {
		st.ProxyServer = srv
		st.HasServer = true
	}
	ovr, ok, err := regReadString(h, "ProxyOverride")
	if err != nil {
		return osProxyState{}, fmt.Errorf("读取 ProxyOverride 失败：%w", err)
	}
	if ok {
		st.ProxyOverride = ovr
		st.HasOverride = true
	}
	return st, nil
}

func (wininetBackend) Write(st osProxyState) error {
	pathPtr, err := syscall.UTF16PtrFromString(regInternetSettingsPath)
	if err != nil {
		return err
	}
	var h syscall.Handle
	if err := syscall.RegOpenKeyEx(hkeyCurrentUser, pathPtr, 0, keySetValue, &h); err != nil {
		return fmt.Errorf("RegOpenKeyEx(write): %w", err)
	}
	defer syscall.RegCloseKey(h)

	if err := regWriteDWORD(h, "ProxyEnable", st.ProxyEnable); err != nil {
		return err
	}
	if st.HasServer {
		if err := regWriteString(h, "ProxyServer", st.ProxyServer); err != nil {
			return err
		}
	} else if st.ProxyEnable == 0 {
		_ = regDeleteValue(h, "ProxyServer")
	}
	if st.HasOverride {
		if err := regWriteString(h, "ProxyOverride", st.ProxyOverride); err != nil {
			return err
		}
	} else if st.ProxyEnable == 0 {
		_ = regDeleteValue(h, "ProxyOverride")
	}

	// Notify WinINet / Explorer / Chromium / Edge of proxy setting change immediately.
	_, _, _ = procInternetSetOption.Call(0, internetOptionSettingsChanged, 0, 0)
	_, _, _ = procInternetSetOption.Call(0, internetOptionRefresh, 0, 0)
	return nil
}

func regReadDWORD(h syscall.Handle, name string) (uint32, bool, error) {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, false, err
	}
	var typ uint32
	var val uint32
	var n uint32 = 4
	err = syscall.RegQueryValueEx(h, namePtr, nil, &typ, (*byte)(unsafe.Pointer(&val)), &n)
	if err != nil {
		if errors.Is(err, errFileNotFound) {
			return 0, false, nil
		}
		return 0, false, err
	}
	if typ != regDWORD {
		return 0, false, nil
	}
	return val, true, nil
}

func regReadString(h syscall.Handle, name string) (string, bool, error) {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return "", false, err
	}
	var typ uint32
	var n uint32
	err = syscall.RegQueryValueEx(h, namePtr, nil, &typ, nil, &n)
	if err != nil {
		if errors.Is(err, errFileNotFound) {
			return "", false, nil
		}
		return "", false, err
	}
	if n == 0 {
		return "", true, nil
	}
	buf := make([]uint16, (n+1)/2)
	err = syscall.RegQueryValueEx(h, namePtr, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &n)
	if err != nil {
		return "", false, err
	}
	return syscall.UTF16ToString(buf), true, nil
}

func regWriteDWORD(h syscall.Handle, name string, val uint32) error {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	r1, _, _ := procRegSetValueExW.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(namePtr)),
		0,
		regDWORD,
		uintptr(unsafe.Pointer(&val)),
		4,
	)
	if r1 != 0 {
		return syscall.Errno(r1)
	}
	return nil
}

func regWriteString(h syscall.Handle, name, val string) error {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	u16, err := syscall.UTF16FromString(val)
	if err != nil {
		return err
	}
	r1, _, _ := procRegSetValueExW.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(namePtr)),
		0,
		regSZ,
		uintptr(unsafe.Pointer(&u16[0])),
		uintptr(len(u16)*2),
	)
	if r1 != 0 {
		return syscall.Errno(r1)
	}
	return nil
}

func regDeleteValue(h syscall.Handle, name string) error {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	r1, _, _ := procRegDeleteValueW.Call(uintptr(h), uintptr(unsafe.Pointer(namePtr)))
	if r1 != 0 && syscall.Errno(r1) != errFileNotFound {
		return syscall.Errno(r1)
	}
	return nil
}

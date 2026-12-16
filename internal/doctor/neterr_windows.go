//go:build windows

package doctor

import (
	"errors"
	"syscall"
)

const (
	wsaEAcces       syscall.Errno = 10013
	wsaEAddrInUse   syscall.Errno = 10048
	wsaEAddrNotAvail syscall.Errno = 10049
	wsaETimedOut    syscall.Errno = 10060
	wsaEConnRefused syscall.Errno = 10061
)

func describePlatformNetError(err error) (string, bool) {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return "", false
	}
	switch errno {
	case wsaEConnRefused:
		return "连接被拒绝（端口未在监听）", true
	case wsaETimedOut:
		return "连接超时", true
	case wsaEAddrInUse:
		return "端口已被其他程序占用（WSAEADDRINUSE）", true
	case wsaEAcces:
		return "端口被 Windows 系统保留或 Hyper-V / WSL2 动态排除（WSAEACCES，请更换端口或用 netsh interface ipv4 show excludedportrange tcp 排查）", true
	case wsaEAddrNotAvail:
		return "监听地址不在本机任何网卡上（WSAEADDRNOTAVAIL）", true
	}
	return "", false
}

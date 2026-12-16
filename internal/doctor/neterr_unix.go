//go:build !windows

package doctor

import (
	"errors"
	"syscall"
)

func describePlatformNetError(err error) (string, bool) {
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		return "连接被拒绝（端口未在监听）", true
	case errors.Is(err, syscall.EADDRINUSE):
		return "端口已被其他进程占用", true
	case errors.Is(err, syscall.EADDRNOTAVAIL):
		return "监听地址不在本机任何网卡上", true
	}
	return "", false
}

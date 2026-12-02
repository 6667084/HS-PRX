//go:build !desktop

package desktop

import "errors"

func Supported() bool {
	return false
}

func Run(opts Options) error {
	return errors.New("当前程序为无头服务器版（不含桌面界面），请使用 `hs-prx serve` 运行")
}

func Quit() {}

func ActivateExisting(pid int) {}

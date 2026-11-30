//go:build !desktop

package desktop

import "errors"

func Supported() bool {
	return false
}

func Run(opts Options) error {
	return errors.New("binary built without desktop UI support; use `hs-prx serve` or build with `-tags desktop`")
}

func Quit() {}

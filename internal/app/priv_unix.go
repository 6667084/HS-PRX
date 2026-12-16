//go:build !windows

package app

import "os"

func isProcessElevated() bool {
	return os.Geteuid() == 0
}

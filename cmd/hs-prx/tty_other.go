//go:build !darwin && !linux

package main

import "os"

// isTerminalFD falls back to a character-device check on platforms without a termios probe.
func isTerminalFD(fd uintptr) bool {
	f := os.NewFile(fd, "")
	if f == nil {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0 && fi.Name() != os.DevNull
}

//go:build !darwin && !linux && !windows

package cli

import (
	"os"
	"os/exec"
)

// isTerminalFD falls back to a character-device check on other platforms without wrapping fd in a new *os.File.
func isTerminalFD(fd uintptr) bool {
	var f *os.File
	switch fd {
	case os.Stdin.Fd():
		f = os.Stdin
	case os.Stdout.Fd():
		f = os.Stdout
	case os.Stderr.Fd():
		f = os.Stderr
	default:
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0 && fi.Name() != os.DevNull
}

func setTerminalEcho(on bool) error {
	arg := "-echo"
	if on {
		arg = "echo"
	}
	cmd := exec.Command("stty", arg)
	cmd.Stdin = os.Stdin
	return cmd.Run()
}

func allowVisibleEchoFallback() bool {
	return true
}

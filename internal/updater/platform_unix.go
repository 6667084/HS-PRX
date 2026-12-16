//go:build !windows

package updater

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
)

func isPermissionErr(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EROFS)
}

func isReadOnlyFSErr(err error) bool {
	return errors.Is(err, syscall.EROFS)
}

// SpawnRelaunchHelperWithOptions spawns a detached shell helper that waits for the current PID
// to exit cleanly, launches the upgraded HS-PRX app or binary, and verifies that the new instance
// actually starts.
func SpawnRelaunchHelperWithOptions(opts RelaunchOptions) error {
	isServeProcess := len(opts.OrigArgs) > 0 && opts.OrigArgs[0] == "serve"
	if os.Getenv("INVOCATION_ID") != "" {
		return nil
	}
	if isServeProcess && IsManagedByServiceManager() {
		return nil
	}

	pid := opts.WaitPID
	if pid <= 0 {
		pid = os.Getpid()
		opts.WaitPID = pid
	}

	var script string
	if runtime.GOOS == "darwin" && opts.TargetKind == "macos_app" && !isServeProcess {
		script = buildMacOSAppRelaunchScript(opts)
	} else {
		execBin := opts.TargetPath
		if runtime.GOOS == "darwin" && opts.TargetKind == "macos_app" {
			execBin = filepath.Join(opts.TargetPath, "Contents", "MacOS", "hs-prx")
		}
		parts := make([]string, 0, 1+len(opts.OrigArgs))
		parts = append(parts, shellQuote(execBin))
		for _, a := range opts.OrigArgs {
			parts = append(parts, shellQuote(a))
		}
		launchCmd := "env -u XPC_SERVICE_NAME -u LAUNCH_JOB_LABEL " + stringsJoinSpace(parts)
		script = fmt.Sprintf(
			"i=0; while kill -0 %d 2>/dev/null && [ $i -lt 150 ]; do sleep 0.2; i=$((i+1)); done; sleep 0.4; nohup %s >/dev/null 2>&1 </dev/null &",
			pid, launchCmd,
		)
	}

	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

func stringsJoinSpace(parts []string) string {
	if len(parts) == 0 {
		return ""
	}
	out := parts[0]
	for _, p := range parts[1:] {
		out += " " + p
	}
	return out
}

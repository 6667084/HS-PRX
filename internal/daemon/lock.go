package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

var ErrAlreadyRunning = errors.New("已有另一个 HS-PRX 实例正在运行")

type InstanceLock struct {
	file *os.File
	path string
}

// AcquireInstanceLock takes a non-blocking exclusive OS flock on runtime/hs-prx.lock so two
// daemon/engine instances never collide on proxy ports or runtime files.
func AcquireInstanceLock(runtimeDir string) (*InstanceLock, error) {
	return acquireNamedLock(runtimeDir, "hs-prx.lock")
}

// WithInstanceLock executes fn while holding an exclusive non-blocking OS flock on
// runtime/hs-prx.lock. This eliminates the TOCTOU window between checking whether a live daemon
// is running and performing an offline config mutation, and surfaces permission/I/O errors
// instead of falsely assuming no daemon is running.
func WithInstanceLock(runtimeDir string, fn func() error) error {
	if runtimeDir == "" {
		return fn()
	}
	lock, err := AcquireInstanceLock(runtimeDir)
	if err != nil {
		return err
	}
	defer lock.Release()
	return fn()
}

// IsInstanceRunning checks non-destructively whether a live HS-PRX instance currently holds
// runtime/hs-prx.lock.
func IsInstanceRunning(runtimeDir string) bool {
	if runtimeDir == "" {
		return false
	}
	path := filepath.Join(runtimeDir, "hs-prx.lock")
	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		return !os.IsNotExist(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN)
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false
}

// AcquireDesktopLock takes a non-blocking exclusive OS flock on runtime/hs-prx-desktop.lock so
// only a single desktop GUI / menu bar tray instance can run per user runtime directory at a time,
// even when both system LaunchDaemon and user LaunchAgent auto-start are enabled simultaneously.
func AcquireDesktopLock(runtimeDir string) (*InstanceLock, error) {
	return acquireNamedLock(runtimeDir, "hs-prx-desktop.lock")
}

// ReadDesktopLockPID reads the PID recorded in hs-prx-desktop.lock (0 if unavailable).
func ReadDesktopLockPID(runtimeDir string) int {
	data, err := os.ReadFile(filepath.Join(runtimeDir, "hs-prx-desktop.lock"))
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(stringTrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

func stringTrimSpace(s string) string {
	start := 0
	for start < len(s) && (s[start] == ' ' || s[start] == '\t' || s[start] == '\r' || s[start] == '\n') {
		start++
	}
	end := len(s)
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\r' || s[end-1] == '\n') {
		end--
	}
	return s[start:end]
}

func acquireNamedLock(runtimeDir, filename string) (*InstanceLock, error) {
	if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(runtimeDir, filename)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open instance lock: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, ErrAlreadyRunning
		}
		return nil, fmt.Errorf("acquire instance lock: %w", err)
	}
	_ = f.Truncate(0)
	_, _ = f.Seek(0, 0)
	_, _ = f.WriteString(strconv.Itoa(os.Getpid()) + "\n")
	_ = f.Sync()
	return &InstanceLock{file: f, path: path}, nil
}

func (l *InstanceLock) Release() {
	if l == nil || l.file == nil {
		return
	}
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	_ = l.file.Close()
	l.file = nil
}

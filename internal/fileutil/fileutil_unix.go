//go:build !windows

package fileutil

import (
	"errors"
	"os"
	"syscall"
)

func setPrivateFileMode(f *os.File, perm os.FileMode) error {
	if perm == 0 {
		perm = 0o600
	}
	return f.Chmod(perm)
}

func replaceFileAtomic(src, dst string) error {
	return os.Rename(src, dst)
}

func syncDirBestEffort(dir string) {
	if df, err := os.Open(dir); err == nil {
		_ = df.Sync()
		_ = df.Close()
	}
}

// LockFile locks f using POSIX flock. When nonBlocking is true and the lock is busy,
// it returns ErrWouldBlock.
func LockFile(f *os.File, exclusive, nonBlocking bool) error {
	if f == nil {
		return errors.New("nil file")
	}
	how := syscall.LOCK_SH
	if exclusive {
		how = syscall.LOCK_EX
	}
	if nonBlocking {
		how |= syscall.LOCK_NB
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return ErrWouldBlock
		}
		return err
	}
	return nil
}

// UnlockFile releases a POSIX flock held on f.
func UnlockFile(f *os.File) error {
	if f == nil {
		return nil
	}
	return syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}

// MkdirAllPrivate creates dir (and parents) with private mode perm.
func MkdirAllPrivate(dir string, perm os.FileMode) error {
	if perm == 0 {
		perm = 0o700
	}
	return os.MkdirAll(dir, perm)
}

// EnsureSystemPrivateDir ensures a system-owned directory exists with restricted permissions.
func EnsureSystemPrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0o750)
	return nil
}

// IsDirWritableByNonAdmins reports whether dir is group- or world-writable on Unix.
func IsDirWritableByNonAdmins(dir string) (bool, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return false, err
	}
	return info.Mode().Perm()&0o022 != 0, nil
}

// FileIdentity returns platform file identity metadata for version caching.
func FileIdentity(path string) (FileID, error) {
	info, err := os.Stat(path)
	if err != nil {
		return FileID{}, err
	}
	id := FileID{
		Size:    info.Size(),
		ModNano: info.ModTime().UnixNano(),
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		id.Dev = uint64(st.Dev)
		id.InoLow = uint64(st.Ino)
	}
	return id, nil
}

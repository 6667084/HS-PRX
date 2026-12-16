package fileutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrWouldBlock indicates a non-blocking lock could not be acquired because another process holds it.
var ErrWouldBlock = errors.New("file lock already held")

// FileID uniquely identifies a file on disk for version/cache invalidation across platforms.
type FileID struct {
	Dev     uint64
	InoHigh uint64
	InoLow  uint64
	Size    int64
	ModNano int64
}

// WriteFileAtomic writes data to path via a sibling temporary file in the same directory,
// syncing to disk before atomically replacing the destination. On Windows it retries briefly
// on transient sharing violations caused by concurrent readers or antivirus scanners.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create parent dir %s: %w", dir, err)
	}
	base := filepath.Base(path)
	tmp, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file for %s: %w", path, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := setPrivateFileMode(tmp, perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file for %s: %w", path, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file for %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file for %s: %w", path, err)
	}

	if err := replaceFileAtomic(tmpPath, path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	cleanup = false
	syncDirBestEffort(dir)
	return nil
}

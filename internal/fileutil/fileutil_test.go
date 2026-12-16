package fileutil

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteFileAtomicAndIdentity(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "state.json")

	if err := WriteFileAtomic(dst, []byte(`{"v":1}`), 0o600); err != nil {
		t.Fatalf("first WriteFileAtomic: %v", err)
	}
	id1, err := FileIdentity(dst)
	if err != nil {
		t.Fatalf("FileIdentity(1): %v", err)
	}
	if id1.Size != 7 {
		t.Fatalf("expected size 7, got %d", id1.Size)
	}

	if err := WriteFileAtomic(dst, []byte(`{"v":2,"ok":true}`), 0o600); err != nil {
		t.Fatalf("second WriteFileAtomic: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != `{"v":2,"ok":true}` {
		t.Fatalf("unexpected content: %q", string(got))
	}
	id2, err := FileIdentity(dst)
	if err != nil {
		t.Fatalf("FileIdentity(2): %v", err)
	}
	if id2.Size != int64(len(got)) {
		t.Fatalf("expected size %d, got %d", len(got), id2.Size)
	}
	// Ensure no leftover temp files.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "state.json" {
		t.Fatalf("unexpected leftover entries: %v", entries)
	}
}

func TestLockFileExclusiveAndReadableHeader(t *testing.T) {
	dir := t.TempDir()
	lockPath := filepath.Join(dir, "hs-prx-desktop.lock")

	f1, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("open f1: %v", err)
	}
	defer f1.Close()

	if err := LockFile(f1, true, true); err != nil {
		t.Fatalf("LockFile f1: %v", err)
	}
	if _, err := f1.WriteString("12345\n"); err != nil {
		t.Fatalf("write PID: %v", err)
	}

	// Reading the PID at offset 0 must succeed even while f1 holds the exclusive lock.
	data, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatalf("ReadFile while locked failed: %v", err)
	}
	if string(data) != "12345\n" {
		t.Fatalf("unexpected lock content: %q", string(data))
	}

	// A second handle trying to acquire the non-blocking exclusive lock must fail with ErrWouldBlock.
	f2, err := os.OpenFile(lockPath, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("open f2: %v", err)
	}
	defer f2.Close()

	err = LockFile(f2, true, true)
	if !errors.Is(err, ErrWouldBlock) {
		t.Fatalf("expected ErrWouldBlock on f2, got %v", err)
	}

	if err := UnlockFile(f1); err != nil {
		t.Fatalf("UnlockFile f1: %v", err)
	}
	if err := LockFile(f2, true, true); err != nil {
		t.Fatalf("LockFile f2 after unlock: %v", err)
	}
	_ = UnlockFile(f2)
}

func TestDesktopActivatePipeNameDeterministicAndScoped(t *testing.T) {
	p1 := DesktopActivatePipeNameFor("S-1-5-21-1000", 2, `/Users/alice/runtime`)
	p2 := DesktopActivatePipeNameFor("S-1-5-21-1000", 2, `/Users/alice/runtime`)
	if p1 != p2 {
		t.Fatalf("pipe name must be deterministic: %q vs %q", p1, p2)
	}
	pOtherSession := DesktopActivatePipeNameFor("S-1-5-21-1000", 3, `/Users/alice/runtime`)
	if p1 == pOtherSession {
		t.Fatalf("different sessions must produce distinct pipe names")
	}
	pOtherUser := DesktopActivatePipeNameFor("S-1-5-21-1001", 2, `/Users/alice/runtime`)
	if p1 == pOtherUser {
		t.Fatalf("different users must produce distinct pipe names")
	}
}

//go:build !windows

package desktop

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// shortTempDir keeps socket paths well under the sun_path limit (t.TempDir on macOS is long).
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "hsa")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestActivateSocketPathFor(t *testing.T) {
	if got := activateSocketPathFor("", "/run/user/1000"); got != "" {
		t.Fatalf("empty runtime dir: got %q", got)
	}
	if got := activateSocketPathFor("/home/u/.local/share/hs-prx/runtime", ""); got != "/home/u/.local/share/hs-prx/runtime/desktop-activate.sock" {
		t.Fatalf("normal path: got %q", got)
	}
	long := "/" + strings.Repeat("d", 120) + "/runtime"
	a := activateSocketPathFor(long, "/run/user/1000")
	if !strings.HasPrefix(a, "/run/user/1000/hs-prx-") || len(a) > maxUnixSocketPath {
		t.Fatalf("long runtime dir should fall back to the XDG runtime dir: got %q", a)
	}
	if b := activateSocketPathFor(long+"/", "/run/user/1000"); b != a {
		t.Fatalf("fallback name must be stable for the same directory: %q vs %q", a, b)
	}
	if c := activateSocketPathFor(long+"2", "/run/user/1000"); c == a {
		t.Fatal("different runtime dirs must not share a fallback socket")
	}
	if got := activateSocketPathFor(long, ""); got != "" {
		t.Fatalf("long path without XDG runtime dir must disable activation, got %q", got)
	}
}

func TestActivateSocketDeliversShowAndCleansUp(t *testing.T) {
	path := filepath.Join(shortTempDir(t), activateSocketName)
	var shows atomic.Int32
	l := listenActivate(path, func() { shows.Add(1) })
	if l == nil {
		t.Fatal("listen failed")
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket must exist with mode 0600: %v %v", fi, err)
	}
	if !requestActivate(path, time.Second) {
		t.Fatal("request not delivered")
	}
	waitFor(t, func() bool { return shows.Load() == 1 })
	l.Close()
	l.Close() // the quit path and the deferred cleanup both close it
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("socket file must be removed on close, err=%v", err)
	}
	if requestActivate(path, 0) {
		t.Fatal("request must fail once the instance is gone")
	}
}

func TestActivateSocketCloseKeepsNewerInstanceSocket(t *testing.T) {
	path := filepath.Join(shortTempDir(t), activateSocketName)
	old := listenActivate(path, func() {})
	if old == nil {
		t.Fatal("listen failed")
	}
	var newer atomic.Int32
	cur := listenActivate(path, func() { newer.Add(1) })
	if cur == nil {
		t.Fatal("second listen failed")
	}
	defer cur.Close()
	old.Close() // the exiting instance must not delete the newer instance's socket
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("newer instance socket was removed: %v", err)
	}
	if !requestActivate(path, time.Second) {
		t.Fatal("newer instance not reachable")
	}
	waitFor(t, func() bool { return newer.Load() == 1 })
}

func TestActivateRequestWaitsForStartingInstance(t *testing.T) {
	path := filepath.Join(shortTempDir(t), activateSocketName)
	var shows atomic.Int32
	done := make(chan *activateListener, 1)
	go func() {
		time.Sleep(400 * time.Millisecond)
		done <- listenActivate(path, func() { shows.Add(1) })
	}()
	if !requestActivate(path, 3*time.Second) {
		t.Fatal("request should be delivered once the instance starts listening")
	}
	l := <-done
	defer l.Close()
	waitFor(t, func() bool { return shows.Load() == 1 })
}

func TestActivateSocketIgnoresOtherMessages(t *testing.T) {
	path := filepath.Join(shortTempDir(t), activateSocketName)
	var shows atomic.Int32
	l := listenActivate(path, func() { shows.Add(1) })
	if l == nil {
		t.Fatal("listen failed")
	}
	defer l.Close()
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = conn.Write([]byte("quit\n"))
	_ = conn.Close()
	if !requestActivate(path, time.Second) {
		t.Fatal("request not delivered")
	}
	waitFor(t, func() bool { return shows.Load() >= 1 })
	time.Sleep(50 * time.Millisecond)
	if n := shows.Load(); n != 1 {
		t.Fatalf("only the show request may trigger activation, got %d", n)
	}
}

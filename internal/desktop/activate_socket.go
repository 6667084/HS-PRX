//go:build !windows

package desktop

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// A second launch of the desktop app asks the running instance (holder of the desktop lock) to
// show its window through a per-user Unix socket. A signal is not usable for this on Linux:
// WebKitGTK's JavaScriptCore already owns SIGUSR1 for garbage collection.

const (
	activateSocketName = "desktop-activate.sock"
	// sun_path holds 108 bytes on Linux and 104 on macOS (including the terminating NUL).
	maxUnixSocketPath = 100
)

// activateSocketPathFor returns the socket path for a runtime directory. When that path would
// not fit into a Unix socket address (very long custom HS_PRX_DATA_DIR), a name derived from the
// runtime directory inside the user's private XDG runtime directory is used instead, so that
// both the listening instance and later launches agree on it. "" means activation is unavailable.
func activateSocketPathFor(runtimeDir, xdgRuntimeDir string) string {
	runtimeDir = strings.TrimSpace(runtimeDir)
	if runtimeDir == "" {
		return ""
	}
	p := filepath.Join(runtimeDir, activateSocketName)
	if len(p) <= maxUnixSocketPath {
		return p
	}
	xdg := strings.TrimSpace(xdgRuntimeDir)
	if xdg == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(filepath.Clean(runtimeDir)))
	p = filepath.Join(xdg, "hs-prx-"+hex.EncodeToString(sum[:8])+".sock")
	if len(p) > maxUnixSocketPath {
		return ""
	}
	return p
}

type activateListener struct {
	ln        *net.UnixListener
	path      string
	info      os.FileInfo
	closeOnce sync.Once
}

// listenActivate starts accepting activation requests on path and calls onShow for each one.
// The caller must hold the desktop instance lock, so an existing socket file there is stale.
func listenActivate(path string, onShow func()) *activateListener {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil
	}
	_ = os.Remove(path)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil
	}
	// Removal is done by Close, and only while the file is still this listener's (see Close).
	ln.SetUnlinkOnClose(false)
	_ = os.Chmod(path, 0o600)
	info, _ := os.Lstat(path)
	l := &activateListener{ln: ln, path: path, info: info}
	go l.serve(onShow)
	return l
}

func (l *activateListener) serve(onShow func()) {
	for {
		conn, err := l.ln.Accept()
		if err != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 16)
		n, _ := conn.Read(buf)
		_ = conn.Close()
		if strings.TrimSpace(string(buf[:n])) == "show" && onShow != nil {
			onShow()
		}
	}
}

// Close stops listening and removes the socket file only if it is still this listener's. The
// quit path calls it before the desktop lock is released; the SameFile check covers the other
// exits (e.g. an update relaunch), where a newer instance may already have bound the same path.
// Safe to call more than once.
func (l *activateListener) Close() {
	if l == nil {
		return
	}
	l.closeOnce.Do(func() {
		_ = l.ln.Close()
		if l.info == nil {
			return
		}
		if cur, err := os.Lstat(l.path); err == nil && os.SameFile(cur, l.info) {
			_ = os.Remove(l.path)
		}
	})
}

// requestActivate asks the instance listening on path to show its window. The running instance
// takes the desktop lock before its UI (and this socket) is up, so a launch during that start-up
// window keeps retrying for up to wait. It reports whether the request was delivered.
func requestActivate(path string, wait time.Duration) bool {
	if path == "" {
		return false
	}
	deadline := time.Now().Add(wait)
	for {
		conn, err := net.DialTimeout("unix", path, time.Second)
		if err == nil {
			_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
			_, werr := conn.Write([]byte("show\n"))
			_ = conn.Close()
			return werr == nil
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
}

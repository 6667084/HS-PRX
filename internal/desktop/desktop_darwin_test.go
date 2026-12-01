//go:build darwin && desktop

package desktop

import (
	"fmt"
	"net"
	"os"
	"runtime"
	"testing"
	"time"
)

var mainThreadPreserved bool

// TestMain runs on the program's main goroutine. This verifies that desktop's
// init() runtime.LockOSThread() keeps the main goroutine pinned to macOS
// Thread 0 (com.apple.main-thread) even after goroutines, channels, network
// listens, and scheduler yields — matching cmdApp before desktop.Run().
func TestMain(m *testing.M) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err == nil {
		_ = ln.Close()
	}
	done := make(chan struct{})
	go func() {
		time.Sleep(15 * time.Millisecond)
		close(done)
	}()
	<-done
	runtime.Gosched()

	mainThreadPreserved = isMainOSThread()
	if !mainThreadPreserved {
		fmt.Fprintln(os.Stderr, "FAIL: main goroutine migrated off macOS main OS thread (Thread 0)")
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func TestMainOSThreadLockedFromInit(t *testing.T) {
	if !mainThreadPreserved {
		t.Fatal("expected init() to pin main goroutine to macOS Thread 0")
	}
	if !Supported() {
		t.Fatal("expected darwin desktop build to report Supported() == true")
	}
}

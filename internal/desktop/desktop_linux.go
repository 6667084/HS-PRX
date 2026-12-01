//go:build linux && desktop

package desktop

/*
#cgo pkg-config: gtk+-3.0 webkit2gtk-4.1
#include <stdlib.h>

int hs_prx_linux_run(const char *url, const char *title, int minimized);
void hs_prx_linux_update_tray(const char *tooltip);
void hs_prx_linux_show_critical(const char *title, const char *message);
void hs_prx_linux_quit(void);
*/
import "C"

import (
	"errors"
	"os"
	"runtime"
	"sync"
	"unsafe"

	"github.com/6667084/HS-PRX/internal/app"
)

var (
	linuxMu   sync.RWMutex
	linuxOpts Options
)

func init() {
	// Keep the main goroutine pinned to OS Thread 0 from startup so GTK3 / WebKitGTK
	// initialization and gtk_main() always run on the process main thread.
	runtime.LockOSThread()
}

func Supported() bool {
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}

func Run(opts Options) error {
	if !Supported() {
		return errors.New("no graphical session (DISPLAY / WAYLAND_DISPLAY unset)")
	}
	runtime.LockOSThread()
	app.BuildMode = "desktop"

	linuxMu.Lock()
	linuxOpts = opts
	linuxMu.Unlock()

	if opts.Engine != nil {
		opts.Engine.Notifier().SetCriticalDialogHook(func(title, message string) {
			cTitle := C.CString(title)
			cMsg := C.CString(message)
			defer C.free(unsafe.Pointer(cTitle))
			defer C.free(unsafe.Pointer(cMsg))
			C.hs_prx_linux_show_critical(cTitle, cMsg)
		})
		opts.Engine.SetOnChange(func() {
			pushLinuxTray(opts.Engine)
		})
		go pushLinuxTray(opts.Engine)
	}

	title := opts.Title
	if title == "" {
		title = "HS-PRX"
	}
	minimized := C.int(0)
	if opts.Minimized {
		minimized = 1
	}
	cURL := C.CString(opts.URL)
	cTitle := C.CString(title)
	defer C.free(unsafe.Pointer(cURL))
	defer C.free(unsafe.Pointer(cTitle))

	if rc := C.hs_prx_linux_run(cURL, cTitle, minimized); rc != 0 {
		return errors.New("failed to initialize GTK desktop UI")
	}
	return nil
}

func Quit() {
	C.hs_prx_linux_quit()
}

func pushLinuxTray(eng *app.Engine) {
	if eng == nil {
		return
	}
	model := BuildTrayModel(eng.Status())
	cTip := C.CString(model.LinesJoined())
	defer C.free(unsafe.Pointer(cTip))
	C.hs_prx_linux_update_tray(cTip)
}

//export hsPrxLinuxProbeNow
func hsPrxLinuxProbeNow() {
	linuxMu.RLock()
	eng := linuxOpts.Engine
	linuxMu.RUnlock()
	if eng == nil {
		return
	}
	go func() {
		eng.ProbeAll()
	}()
}

//export hsPrxLinuxOnQuit
func hsPrxLinuxOnQuit() {
	linuxMu.RLock()
	fn := linuxOpts.OnQuit
	linuxMu.RUnlock()
	if fn != nil {
		fn()
	}
}

//go:build darwin && desktop

package desktop

/*
#cgo darwin CFLAGS: -x objective-c -fobjc-arc
#cgo darwin LDFLAGS: -framework Cocoa -framework WebKit
#include <stdlib.h>

int hs_prx_darwin_is_main_thread(void);
int hs_prx_darwin_run(const char *url, const char *title, int minimized);
void hs_prx_darwin_update_tray(const char *badge, const char *lines, const char *routeMode, const char *lang);
void hs_prx_darwin_show_critical(const char *title, const char *message);
void hs_prx_darwin_quit(void);
*/
import "C"

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"unsafe"

	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/config"
)

func init() {
	// AppKit / Cocoa MUST run on OS Thread 0 (com.apple.main-thread).
	// Locking in init() preserves the Go runtime's initial main-thread lock
	// across startup I/O and goroutine creation so desktop.Run() always enters
	// [NSApp run] on the main thread instead of a worker thread.
	runtime.LockOSThread()
}

func isMainOSThread() bool {
	return C.hs_prx_darwin_is_main_thread() != 0
}

var (
	activeMu   sync.RWMutex
	activeOpts Options
)

func Supported() bool {
	return true
}

func Run(opts Options) error {
	runtime.LockOSThread()
	app.BuildMode = "desktop"

	activeMu.Lock()
	activeOpts = opts
	activeMu.Unlock()

	if opts.Engine != nil {
		opts.Engine.Notifier().SetCriticalDialogHook(func(title, message string) {
			cTitle := C.CString(title)
			cMsg := C.CString(message)
			defer C.free(unsafe.Pointer(cTitle))
			defer C.free(unsafe.Pointer(cMsg))
			C.hs_prx_darwin_show_critical(cTitle, cMsg)
		})
		opts.Engine.SetOnChange(func() {
			pushTrayUpdate(opts.Engine)
		})
		go pushTrayUpdate(opts.Engine)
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

	if rc := C.hs_prx_darwin_run(cURL, cTitle, minimized); rc != 0 {
		return errors.New("macOS desktop UI must run on the main OS thread")
	}
	return nil
}

func Quit() {
	C.hs_prx_darwin_quit()
}

func pushTrayUpdate(eng *app.Engine) {
	if eng == nil {
		return
	}
	model := BuildTrayModel(eng.Status())
	cBadge := C.CString(model.Badge)
	cLines := C.CString(model.LinesJoined())
	cMode := C.CString(model.RoutingMode)
	cLang := C.CString(model.Language)
	defer C.free(unsafe.Pointer(cBadge))
	defer C.free(unsafe.Pointer(cLines))
	defer C.free(unsafe.Pointer(cMode))
	defer C.free(unsafe.Pointer(cLang))
	C.hs_prx_darwin_update_tray(cBadge, cLines, cMode, cLang)
}

//export hsPrxDarwinSetRoutingMode
func hsPrxDarwinSetRoutingMode(cMode *C.char) {
	mode := C.GoString(cMode)
	activeMu.RLock()
	eng := activeOpts.Engine
	activeMu.RUnlock()
	if eng == nil {
		return
	}
	go func() {
		_, _ = eng.UpdateConfig(context.Background(), func(c *config.Config) error {
			c.Routing.Mode = mode
			return nil
		}, true)
	}()
}

//export hsPrxDarwinProbeNow
func hsPrxDarwinProbeNow() {
	activeMu.RLock()
	eng := activeOpts.Engine
	activeMu.RUnlock()
	if eng == nil {
		return
	}
	go func() {
		eng.ProbeAll()
	}()
}

//export hsPrxDarwinOnQuit
func hsPrxDarwinOnQuit() {
	activeMu.RLock()
	fn := activeOpts.OnQuit
	activeMu.RUnlock()
	if fn != nil {
		fn()
	}
}

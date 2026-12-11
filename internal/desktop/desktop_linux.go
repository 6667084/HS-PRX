//go:build linux && desktop

package desktop

/*
#cgo pkg-config: gtk+-3.0 webkit2gtk-4.1
#include <stdlib.h>

int hs_prx_linux_run(const char *url, const char *title, int minimized, int hide_taskbar, int hide_tray);
void hs_prx_linux_update_tray(const char *tooltip, const char *route_mode, int core_running, const char *app_update_latest, int hide_taskbar, int hide_tray);
void hs_prx_linux_show_critical(const char *title, const char *message);
void hs_prx_linux_quit(void);
void hs_prx_linux_activate(void);
*/
import "C"

import (
	"context"
	"errors"
	"net/http"
	"os"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/config"
)

var (
	linuxMu       sync.RWMutex
	linuxOpts     Options
	linuxActivate *activateListener
)

func init() {
	// Keep the main goroutine pinned to OS Thread 0 from startup so GTK3 / WebKitGTK
	// initialization and gtk_main() always run on the process main thread.
	runtime.LockOSThread()
}

func Supported() bool {
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}

func boolToCInt(v bool) C.int {
	if v {
		return 1
	}
	return 0
}

func Run(opts Options) error {
	if !Supported() {
		return errors.New("未检测到图形桌面会话（DISPLAY / WAYLAND_DISPLAY 未设置）")
	}
	runtime.LockOSThread()
	app.BuildMode = "desktop"

	linuxMu.Lock()
	linuxOpts = opts
	linuxMu.Unlock()

	initDesk := resolveInitialDesktopConfig(opts)
	watchCtx, watchCancel := context.WithCancel(context.Background())
	defer watchCancel()

	// A second launch (app menu, autostart while running) asks this instance to show its window
	// through ActivateExisting (see activate_socket.go).
	if l := listenActivate(activateSocketPath(), func() { C.hs_prx_linux_activate() }); l != nil {
		linuxMu.Lock()
		linuxActivate = l
		linuxMu.Unlock()
		defer l.Close()
	}

	if opts.Engine != nil {
		opts.Engine.Notifier().SetCriticalDialogHook(func(title, message string) {
			showLinuxCritical(title, message)
		})
		opts.Engine.SetOnChange(func() {
			pushLinuxSnapshot(opts.Engine.Status())
		})
		go pushLinuxSnapshot(opts.Engine.Status())
	} else if opts.APIURL != "" {
		go watchAttachedDaemon(watchCtx, opts.AttachTarget, opts.APIURL, opts.APIToken, opts.DesktopKey,
			func(snap app.StatusSnapshot) {
				pushLinuxSnapshot(snap)
			},
			func(title, message string) {
				showLinuxCritical(title, message)
			},
			nil,
			opts.OnAppRestart,
		)
	}

	title := opts.Title
	if title == "" {
		title = "HS-PRX"
	}
	cURL := C.CString(opts.URL)
	cTitle := C.CString(title)
	defer C.free(unsafe.Pointer(cURL))
	defer C.free(unsafe.Pointer(cTitle))

	if rc := C.hs_prx_linux_run(
		cURL,
		cTitle,
		boolToCInt(opts.Minimized),
		boolToCInt(initDesk.HideDockIcon),
		boolToCInt(initDesk.HideMenuBarIcon),
	); rc != 0 {
		return errors.New("初始化 GTK 桌面界面失败")
	}
	return nil
}

func Quit() {
	C.hs_prx_linux_quit()
}

// activateSocketPath is the per-user socket a running desktop instance listens on.
func activateSocketPath() string {
	paths, err := config.ResolvePaths()
	if err != nil {
		return ""
	}
	return activateSocketPathFor(paths.RuntimeDir, os.Getenv("XDG_RUNTIME_DIR"))
}

// ActivateExisting asks the already running desktop instance (holder of the desktop lock) to
// bring its window forward. pid is unused on Linux: the request goes through the instance's
// per-user socket, so nothing can ever be delivered to an unrelated process.
func ActivateExisting(pid int) {
	_ = pid
	requestActivate(activateSocketPath(), 5*time.Second)
}

func showLinuxCritical(title, message string) {
	cTitle := C.CString(title)
	cMsg := C.CString(message)
	defer C.free(unsafe.Pointer(cTitle))
	defer C.free(unsafe.Pointer(cMsg))
	C.hs_prx_linux_show_critical(cTitle, cMsg)
}

func pushLinuxSnapshot(snap app.StatusSnapshot) {
	model := BuildTrayModel(snap)
	cTip := C.CString(model.LinesJoined())
	cMode := C.CString(model.RoutingMode)
	cUpd := C.CString(model.AppUpdateLatest)
	defer C.free(unsafe.Pointer(cTip))
	defer C.free(unsafe.Pointer(cMode))
	defer C.free(unsafe.Pointer(cUpd))
	C.hs_prx_linux_update_tray(
		cTip,
		cMode,
		boolToCInt(model.CoreRunning),
		cUpd,
		boolToCInt(model.Desktop.HideDockIcon),
		boolToCInt(model.Desktop.HideMenuBarIcon),
	)
}

//export hsPrxLinuxToggleCore
func hsPrxLinuxToggleCore(wantRunning C.int) {
	linuxMu.RLock()
	opts := linuxOpts
	linuxMu.RUnlock()
	start := wantRunning != 0
	if opts.Engine != nil {
		go func() {
			if start {
				_ = opts.Engine.StartCore(context.Background())
			} else {
				_ = opts.Engine.StopCore()
			}
		}()
		return
	}
	if opts.APIURL != "" {
		go func() {
			path := "/api/core/stop"
			if start {
				path = "/api/core/start"
			}
			_ = opts.daemonAPIDo(http.MethodPost, path, map[string]any{}, nil)
		}()
	}
}

//export hsPrxLinuxSetRoutingMode
func hsPrxLinuxSetRoutingMode(cMode *C.char) {
	mode := C.GoString(cMode)
	linuxMu.RLock()
	opts := linuxOpts
	linuxMu.RUnlock()
	if opts.Engine != nil {
		go func() {
			if opts.Engine.Config().Routing.Mode == mode {
				return
			}
			_, _ = opts.Engine.UpdateConfig(context.Background(), func(c *config.Config) error {
				c.Routing.Mode = mode
				return nil
			}, true)
		}()
		return
	}
	if opts.APIURL != "" {
		go func() {
			var rt config.RoutingConfig
			if err := opts.daemonAPIDo(http.MethodGet, "/api/routing", nil, &rt); err == nil {
				if rt.Mode == mode {
					return
				}
				rt.Mode = mode
				_ = opts.daemonAPIDo(http.MethodPut, "/api/routing", rt, nil)
			}
		}()
	}
}

//export hsPrxLinuxProbeNow
func hsPrxLinuxProbeNow() {
	linuxMu.RLock()
	opts := linuxOpts
	linuxMu.RUnlock()
	if opts.Engine != nil {
		go func() {
			opts.Engine.ProbeAll()
		}()
		return
	}
	if opts.APIURL != "" {
		go func() {
			_ = opts.daemonAPIDo(http.MethodPost, "/api/nodes/probe", map[string]string{}, nil)
		}()
	}
}

//export hsPrxLinuxOnQuit
func hsPrxLinuxOnQuit() {
	linuxMu.RLock()
	fn := linuxOpts.OnQuit
	activate := linuxActivate
	linuxMu.RUnlock()
	// Stop answering activation requests before OnQuit releases the desktop lock, so the socket
	// file is gone before a new instance can take over and bind the same path.
	activate.Close()
	if fn != nil {
		fn()
	}
}

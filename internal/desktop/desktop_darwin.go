//go:build darwin && desktop

package desktop

/*
#cgo darwin CFLAGS: -x objective-c -fobjc-arc
#cgo darwin LDFLAGS: -framework Cocoa -framework WebKit -framework UserNotifications -framework Network -framework CoreText
#include <stdlib.h>

int hs_prx_darwin_is_main_thread(void);
int hs_prx_darwin_run(const char *url, const char *title, int minimized, int popoverMode, int hideDockIcon, int hideMenuBarIcon);
void hs_prx_darwin_update_tray(const char *badge, int coreRunning, const char *lines, const char *routeMode, const char *appUpdateLatest, int popoverMode, int hideDockIcon, int hideMenuBarIcon);
void hs_prx_darwin_show_critical(const char *title, const char *message);
int hs_prx_darwin_send_notification(const char *title, const char *message, int urgent);
int hs_prx_darwin_notification_status(int refresh);
int hs_prx_darwin_request_notification_permission(int openSettingsIfDenied);
void hs_prx_darwin_quit(void);
void hs_prx_darwin_activate_existing(int pid);
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/notify"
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

func boolToCInt(v bool) C.int {
	if v {
		return 1
	}
	return 0
}

func Run(opts Options) error {
	runtime.LockOSThread()
	app.BuildMode = "desktop"

	activeMu.Lock()
	activeOpts = opts
	activeMu.Unlock()

	initDesk := resolveInitialDesktopConfig(opts)

	watchCtx, watchCancel := context.WithCancel(context.Background())
	defer watchCancel()

	if opts.Engine != nil {
		opts.Engine.Notifier().SetCriticalDialogHook(func(title, message string) {
			showDarwinCritical(title, message)
		})
		opts.Engine.Notifier().SetDesktopNotifyHook(func(title, message string, urgent bool) bool {
			return sendDarwinNotification(title, message, urgent)
		})
		opts.Engine.Notifier().SetNotifyPermissionHook(func(mode string) notify.PermissionInfo {
			return darwinNotificationPermission(mode)
		})
		opts.Engine.SetOnChange(func() {
			pushTraySnapshot(opts.Engine.Status())
		})
		go pushTraySnapshot(opts.Engine.Status())
	} else if opts.APIURL != "" {
		go watchAttachedDaemon(watchCtx, opts.AttachTarget, opts.APIURL, opts.APIToken, opts.DesktopKey,
			func(snap app.StatusSnapshot) {
				pushTraySnapshot(snap)
			},
			func(title, message string) {
				showDarwinCritical(title, message)
			},
			func(title, message string, urgent bool) {
				_ = sendDarwinNotification(title, message, urgent)
			},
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

	if rc := C.hs_prx_darwin_run(
		cURL,
		cTitle,
		boolToCInt(opts.Minimized),
		boolToCInt(initDesk.PopoverMode),
		boolToCInt(initDesk.HideDockIcon),
		boolToCInt(initDesk.HideMenuBarIcon),
	); rc != 0 {
		return errors.New("macOS 桌面界面必须在主系统线程运行")
	}
	return nil
}

func Quit() {
	C.hs_prx_darwin_quit()
}

func ActivateExisting(pid int) {
	C.hs_prx_darwin_activate_existing(C.int(pid))
}

func showDarwinCritical(title, message string) {
	cTitle := C.CString(title)
	cMsg := C.CString(message)
	defer C.free(unsafe.Pointer(cTitle))
	defer C.free(unsafe.Pointer(cMsg))
	C.hs_prx_darwin_show_critical(cTitle, cMsg)
}

func sendDarwinNotification(title, message string, urgent bool) bool {
	cTitle := C.CString(title)
	cMsg := C.CString(message)
	defer C.free(unsafe.Pointer(cTitle))
	defer C.free(unsafe.Pointer(cMsg))
	return C.hs_prx_darwin_send_notification(cTitle, cMsg, boolToCInt(urgent)) != 0
}

func darwinNotificationPermission(mode string) notify.PermissionInfo {
	var code C.int
	switch mode {
	case "request":
		code = C.hs_prx_darwin_request_notification_permission(1)
	case "refresh":
		code = C.hs_prx_darwin_notification_status(1)
	default:
		code = C.hs_prx_darwin_notification_status(0)
	}
	switch int(code) {
	case 2:
		return notify.PermissionInfo{
			Status:    notify.PermAuthorized,
			Supported: true,
			Message:   "macOS 原生通知权限已授权（支持前台横幅与高优先级强提醒）",
		}
	case 1:
		msg := "macOS 系统通知权限已关闭；点击按钮可直达“系统设置 → 通知 → HS-PRX”重新开启"
		if mode == "request" {
			msg = "已为您打开“系统设置 → 通知”，请在列表中找到 HS-PRX 并允许通知"
		}
		return notify.PermissionInfo{
			Status:    notify.PermDenied,
			Supported: true,
			Message:   msg,
		}
	case 0:
		msg := "尚未向 macOS 授权系统通知；点击按钮将弹出系统通知授权提示"
		if mode == "request" {
			msg = "已向 macOS 发起通知授权请求，请在屏幕右上角系统提示中点击“允许”"
		}
		return notify.PermissionInfo{
			Status:    notify.PermNotDetermined,
			Supported: true,
			Message:   msg,
		}
	default:
		return notify.PermissionInfo{
			Status:    notify.PermUnsupported,
			Supported: false,
			Message:   "当前未在 HS-PRX.app 应用包内运行，无法注册 macOS 通知中心权限；请直接打开 HS-PRX.app",
		}
	}
}

//export hsPrxDarwinOnNotifyPermChanged
func hsPrxDarwinOnNotifyPermChanged() {
	activeMu.RLock()
	eng := activeOpts.Engine
	activeMu.RUnlock()
	if eng != nil {
		go eng.NotifyChange()
	}
}

func pushTraySnapshot(snap app.StatusSnapshot) {
	model := BuildTrayModel(snap)
	cBadge := C.CString(model.Badge)
	cLines := C.CString(model.LinesJoined())
	cMode := C.CString(model.RoutingMode)
	cUpdate := C.CString(model.AppUpdateLatest)
	defer C.free(unsafe.Pointer(cBadge))
	defer C.free(unsafe.Pointer(cLines))
	defer C.free(unsafe.Pointer(cMode))
	defer C.free(unsafe.Pointer(cUpdate))
	C.hs_prx_darwin_update_tray(
		cBadge,
		boolToCInt(model.CoreRunning),
		cLines,
		cMode,
		cUpdate,
		boolToCInt(model.Desktop.PopoverMode),
		boolToCInt(model.Desktop.HideDockIcon),
		boolToCInt(model.Desktop.HideMenuBarIcon),
	)
}

//export hsPrxDarwinFreshDesktopURL
func hsPrxDarwinFreshDesktopURL() *C.char {
	activeMu.RLock()
	opts := activeOpts
	activeMu.RUnlock()
	u := opts.URL
	if opts.FreshURL != nil {
		if fresh := opts.FreshURL(); fresh != "" {
			u = fresh
		}
	}
	return C.CString(u)
}

//export hsPrxDarwinSetRoutingMode
func hsPrxDarwinSetRoutingMode(cMode *C.char) {
	mode := C.GoString(cMode)
	activeMu.RLock()
	opts := activeOpts
	activeMu.RUnlock()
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
			if err := opts.daemonAPIDo(http.MethodPatch, "/api/routing", map[string]any{"mode": mode}, nil); err != nil {
				fmt.Fprintf(os.Stderr, "hs-prx: 切换分流模式失败：%v\n", err)
			}
		}()
	}
}

//export hsPrxDarwinToggleCore
func hsPrxDarwinToggleCore(wantRunning C.int) {
	activeMu.RLock()
	opts := activeOpts
	activeMu.RUnlock()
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

//export hsPrxDarwinProbeNow
func hsPrxDarwinProbeNow() {
	activeMu.RLock()
	opts := activeOpts
	activeMu.RUnlock()
	if opts.Engine != nil {
		go func() {
			opts.Engine.ProbeAllWithMode("real")
		}()
		return
	}
	if opts.APIURL != "" {
		go func() {
			_ = opts.daemonAPIDo(http.MethodPost, "/api/nodes/probe", map[string]string{"mode": "real"}, nil)
		}()
	}
}

//export hsPrxDarwinUpdateDesktop
func hsPrxDarwinUpdateDesktop(popoverMode, hideDockIcon, hideMenuBarIcon C.int) {
	activeMu.RLock()
	opts := activeOpts
	activeMu.RUnlock()

	apply := func(d *config.DesktopConfig) {
		d.PopoverMode = popoverMode != 0
		d.HideDockIcon = hideDockIcon != 0
		d.HideMenuBarIcon = hideMenuBarIcon != 0
		if d.HideMenuBarIcon {
			d.HideDockIcon = false
			d.PopoverMode = false
		}
	}

	if opts.Engine != nil {
		go func() {
			_, _ = opts.Engine.UpdateConfig(context.Background(), func(c *config.Config) error {
				apply(&c.Desktop)
				return nil
			}, false)
		}()
		return
	}
	if opts.APIURL != "" {
		go func() {
			pop := popoverMode != 0
			hideDock := hideDockIcon != 0
			hideMenu := hideMenuBarIcon != 0
			if hideMenu {
				hideDock = false
				pop = false
			}
			payload := map[string]any{
				"popover_mode":       pop,
				"hide_dock_icon":     hideDock,
				"hide_menu_bar_icon": hideMenu,
			}
			if err := opts.daemonAPIDo(http.MethodPatch, "/api/desktop", payload, nil); err != nil {
				fmt.Fprintf(os.Stderr, "hs-prx: 更新桌面显示设置失败：%v\n", err)
			}
		}()
	}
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

//export hsPrxDarwinOnRelaunchApp
func hsPrxDarwinOnRelaunchApp(cKind, cPath, cVer *C.char, serverPID C.int) {
	kind := C.GoString(cKind)
	path := C.GoString(cPath)
	ver := C.GoString(cVer)
	spid := int(serverPID)
	activeMu.RLock()
	fn := activeOpts.OnAppRestart
	activeMu.RUnlock()
	if fn != nil {
		// Brief delay lets the WebView finish painting the "restarting" toast before quitting.
		go func() {
			time.Sleep(350 * time.Millisecond)
			fn(kind, path, ver, spid)
		}()
	}
}

func dispatchDarwinPowerNetworkEvent(event string) {
	activeMu.RLock()
	opts := activeOpts
	activeMu.RUnlock()
	if opts.Engine != nil {
		switch event {
		case "sleep":
			opts.Engine.HandleSystemSleep()
		case "wake":
			opts.Engine.HandleSystemWake()
		case "network_online":
			opts.Engine.HandleNetworkPathChanged(true)
		case "network_offline":
			opts.Engine.HandleNetworkPathChanged(false)
		}
		return
	}
	if opts.APIURL != "" {
		go func() {
			_ = opts.daemonAPIDo(http.MethodPost, "/api/desktop/power-network", map[string]string{"event": event}, nil)
		}()
	}
}

//export hsPrxDarwinOnSystemSleep
func hsPrxDarwinOnSystemSleep() {
	go dispatchDarwinPowerNetworkEvent("sleep")
}

//export hsPrxDarwinOnSystemWake
func hsPrxDarwinOnSystemWake() {
	go dispatchDarwinPowerNetworkEvent("wake")
}

//export hsPrxDarwinOnNetworkPathChanged
func hsPrxDarwinOnNetworkPathChanged(online C.int) {
	if online != 0 {
		go dispatchDarwinPowerNetworkEvent("network_online")
	} else {
		go dispatchDarwinPowerNetworkEvent("network_offline")
	}
}

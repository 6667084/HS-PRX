//go:build windows && desktop && cgo

package desktop

/*
#cgo windows CFLAGS: -I${SRCDIR}/webview2sdk -Wno-unknown-pragmas -DCOBJMACROS -DUNICODE -D_UNICODE -D_WIN32_WINNT=0x0A00 -DNTDDI_VERSION=0x0A000008 -std=c11
#cgo windows LDFLAGS: -luser32 -lgdi32 -lshell32 -lole32 -lcomdlg32 -ldwmapi -lshlwapi -liphlpapi -ladvapi32 -luuid
#include <stdlib.h>
#include "desktop_windows.h"
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"github.com/6667084/HS-PRX/internal/app"
	"github.com/6667084/HS-PRX/internal/config"
	"github.com/6667084/HS-PRX/internal/fileutil"
	"github.com/6667084/HS-PRX/internal/notify"
)

var (
	winMu       sync.RWMutex
	winOpts     Options
	winPipeSrv  *winActivateServer
	winToastFn  func(title, message string, urgent bool) bool
)

func init() {
	// Pin the initial goroutine to OS Thread 0 so Win32 STA COM / WebView2 / message loop
	// always execute on the same UI thread.
	runtime.LockOSThread()
}

// SetWinToastHook lets the V2 native WinRT Action Center toast module plug in cleanly while
// falling back to Shell_NotifyIconW balloons when unavailable.
func SetWinToastHook(fn func(title, message string, urgent bool) bool) {
	winMu.Lock()
	winToastFn = fn
	winMu.Unlock()
}

func Supported() bool {
	return true
}

func boolToCInt(v bool) C.int {
	if v {
		return 1
	}
	return 0
}

func parseTrustedOrigin(rawURL string) (host string, port int) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "127.0.0.1", 0
	}
	h, pStr, err := net.SplitHostPort(u.Host)
	if err != nil {
		return "127.0.0.1", 0
	}
	p, err := strconv.Atoi(pStr)
	if err != nil || p <= 0 || p > 65535 {
		return "127.0.0.1", 0
	}
	return strings.Trim(h, "[]"), p
}

func buildPopoverURL(mainURL string) string {
	u, err := url.Parse(strings.TrimSpace(mainURL))
	if err != nil {
		return mainURL
	}
	q := u.Query()
	q.Set("desktop", "1")
	q.Set("view", "popover")
	u.RawQuery = q.Encode()
	return u.String()
}

func Run(opts Options) error {
	runtime.LockOSThread()
	app.BuildMode = "desktop"

	winMu.Lock()
	winOpts = opts
	winMu.Unlock()

	initDesk := resolveInitialDesktopConfig(opts)
	watchCtx, watchCancel := context.WithCancel(context.Background())
	defer watchCancel()

	paths, _ := config.ResolvePaths()
	if opts.Engine != nil {
		paths = opts.Engine.Paths()
	}
	wv2Dir := config.WebView2UserDataDir(paths)
	_ = fileutil.MkdirAllPrivate(wv2Dir, 0o700)

	// Per-user, per-session Named Pipe server for single-instance activation and graceful
	// update shutdown coordination (`activate`, `query-status`, `prepare-update`, `quit-for-update`).
	pipeSrv := startWinActivateServer(paths.RuntimeDir, winPipeHandlers{
		OnActivate: func() {
			C.hs_prx_win_activate()
		},
		OnQueryStatus: func() map[string]any {
			if opts.Engine != nil {
				st := opts.Engine.Status()
				return map[string]any{
					"version":      st.Version,
					"core_running": st.Core.Running,
					"api_listen":   st.APIListen,
				}
			}
			return map[string]any{"attached": true}
		},
		OnQuitForUpdate: func() {
			Quit()
		},
	})
	winMu.Lock()
	winPipeSrv = pipeSrv
	winMu.Unlock()
	defer pipeSrv.Close()

	if opts.Engine != nil {
		opts.Engine.Notifier().SetCriticalDialogHook(func(title, message string) {
			showWinCritical(title, message)
		})
		opts.Engine.Notifier().SetDesktopNotifyHook(func(title, message string, urgent bool) bool {
			return sendWinNotification(title, message, urgent)
		})
		opts.Engine.Notifier().SetNotifyPermissionHook(func(_ string) notify.PermissionInfo {
			return notify.PermissionInfo{
				Status:    notify.PermSystemNative,
				Supported: true,
				Message:   "Windows 系统通知已就绪（通过通知中心 / 托盘气泡展示，实际弹出受系统勿扰与专注助手策略控制）",
			}
		})
		opts.Engine.SetOnChange(func() {
			pushWinSnapshot(opts.Engine.Status())
		})
		go pushWinSnapshot(opts.Engine.Status())
	} else if opts.APIURL != "" {
		go watchAttachedDaemon(watchCtx, opts.AttachTarget, opts.APIURL, opts.APIToken, opts.DesktopKey,
			func(snap app.StatusSnapshot) {
				pushWinSnapshot(snap)
			},
			func(title, message string) {
				showWinCritical(title, message)
			},
			func(title, message string, urgent bool) {
				_ = sendWinNotification(title, message, urgent)
			},
			opts.OnAppRestart,
		)
	}

	title := opts.Title
	if title == "" {
		title = "HS-PRX"
	}
	// Strip any accidental query secrets; WebView2 injects X-HS-PRX-Desktop-Key via WebResourceRequested.
	cleanMainURL := stripURLSecrets(opts.URL)
	cleanPopoverURL := buildPopoverURL(cleanMainURL)
	expHost, expPort := parseTrustedOrigin(cleanMainURL)

	cURL := C.CString(cleanMainURL)
	cPopURL := C.CString(cleanPopoverURL)
	cTitle := C.CString(title)
	cUserData := C.CString(wv2Dir)
	cHost := C.CString(expHost)
	cKey := C.CString(opts.DesktopKey)
	defer C.free(unsafe.Pointer(cURL))
	defer C.free(unsafe.Pointer(cPopURL))
	defer C.free(unsafe.Pointer(cTitle))
	defer C.free(unsafe.Pointer(cUserData))
	defer C.free(unsafe.Pointer(cHost))
	defer C.free(unsafe.Pointer(cKey))

	rc := C.hs_prx_win_run(
		cURL,
		cPopURL,
		cTitle,
		cUserData,
		cHost,
		C.int(expPort),
		cKey,
		boolToCInt(opts.Minimized),
		boolToCInt(initDesk.PopoverMode),
		boolToCInt(initDesk.HideDockIcon),
		boolToCInt(initDesk.HideMenuBarIcon),
	)
	switch rc {
	case 0:
		return nil
	case -2:
		return errors.New("未检测到 Microsoft Edge WebView2 运行时组件，请先安装 Evergreen WebView2 Runtime")
	default:
		return fmt.Errorf("初始化 Windows 桌面界面失败（错误码 %d）", int(rc))
	}
}

func stripURLSecrets(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return raw
	}
	q := u.Query()
	q.Del("dk")
	q.Del("token")
	if q.Get("desktop") == "" {
		q.Set("desktop", "1")
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func Quit() {
	C.hs_prx_win_quit()
}

func ActivateExisting(pid int) {
	paths, err := config.ResolvePaths()
	if err != nil {
		return
	}
	RequestActivateWindows(paths.RuntimeDir, pid)
}

func showWinCritical(title, message string) {
	cTitle := C.CString(title)
	cMsg := C.CString(message)
	defer C.free(unsafe.Pointer(cTitle))
	defer C.free(unsafe.Pointer(cMsg))
	C.hs_prx_win_show_critical(cTitle, cMsg)
}

func sendWinNotification(title, message string, urgent bool) bool {
	winMu.RLock()
	toastFn := winToastFn
	winMu.RUnlock()
	if toastFn != nil && toastFn(title, message, urgent) {
		return true
	}
	cTitle := C.CString(title)
	cMsg := C.CString(message)
	defer C.free(unsafe.Pointer(cTitle))
	defer C.free(unsafe.Pointer(cMsg))
	return C.hs_prx_win_send_balloon(cTitle, cMsg, boolToCInt(urgent)) != 0
}

func pushWinSnapshot(snap app.StatusSnapshot) {
	model := BuildTrayModel(snap)
	cBadge := C.CString(model.Badge)
	cTip := C.CString(model.LinesJoined())
	cMode := C.CString(model.RoutingMode)
	cUpd := C.CString(model.AppUpdateLatest)
	defer C.free(unsafe.Pointer(cBadge))
	defer C.free(unsafe.Pointer(cTip))
	defer C.free(unsafe.Pointer(cMode))
	defer C.free(unsafe.Pointer(cUpd))

	C.hs_prx_win_update_tray(
		cBadge,
		boolToCInt(model.CoreRunning),
		cTip,
		cMode,
		cUpd,
		boolToCInt(snap.SystemProxyStatus.Supported),
		boolToCInt(snap.SystemProxyStatus.Active && snap.SystemProxyConfig.Enabled),
		boolToCInt(snap.TUNStatus.Supported),
		boolToCInt(snap.TUNStatus.Active),
		boolToCInt(snap.TUNStatus.Privileged),
		boolToCInt(model.Desktop.PopoverMode),
		boolToCInt(model.Desktop.HideDockIcon),
		boolToCInt(model.Desktop.HideMenuBarIcon),
	)
}

//export hsPrxWinToggleCore
func hsPrxWinToggleCore(wantRunning C.int) {
	winMu.RLock()
	opts := winOpts
	winMu.RUnlock()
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

//export hsPrxWinToggleSysProxy
func hsPrxWinToggleSysProxy(wantOn C.int) {
	winMu.RLock()
	opts := winOpts
	winMu.RUnlock()
	enable := wantOn != 0
	if opts.Engine != nil {
		go func() {
			_, _ = opts.Engine.UpdateConfig(context.Background(), func(c *config.Config) error {
				c.SystemProxy.Enabled = enable
				return nil
			}, false)
		}()
		return
	}
	if opts.APIURL != "" {
		go func() {
			_ = opts.daemonAPIDo(http.MethodPut, "/api/sysproxy", map[string]any{"enabled": enable}, nil)
		}()
	}
}

//export hsPrxWinToggleTUN
func hsPrxWinToggleTUN(wantOn C.int) {
	winMu.RLock()
	opts := winOpts
	winMu.RUnlock()
	enable := wantOn != 0
	if opts.Engine != nil {
		go func() {
			_, err := opts.Engine.UpdateConfig(context.Background(), func(c *config.Config) error {
				c.TUN.Enabled = enable
				if enable {
					c.SystemProxy.Enabled = false
				}
				return nil
			}, true)
			if err != nil {
				showWinCritical("Wintun TUN 切换失败", err.Error())
			}
		}()
		return
	}
	if opts.APIURL != "" {
		go func() {
			if err := opts.daemonAPIDo(http.MethodPut, "/api/tun", map[string]any{
				"enabled":              enable,
				"disable_system_proxy": enable,
			}, nil); err != nil {
				showWinCritical("Wintun TUN 切换失败", err.Error())
			}
		}()
	}
}

//export hsPrxWinSetRoutingMode
func hsPrxWinSetRoutingMode(cMode *C.char) {
	mode := C.GoString(cMode)
	winMu.RLock()
	opts := winOpts
	winMu.RUnlock()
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
			_ = opts.daemonAPIDo(http.MethodPatch, "/api/routing", map[string]any{"mode": mode}, nil)
		}()
	}
}

//export hsPrxWinProbeNow
func hsPrxWinProbeNow() {
	winMu.RLock()
	opts := winOpts
	winMu.RUnlock()
	if opts.Engine != nil {
		go func() { opts.Engine.ProbeAll() }()
		return
	}
	if opts.APIURL != "" {
		go func() { _ = opts.daemonAPIDo(http.MethodPost, "/api/nodes/probe", map[string]string{}, nil) }()
	}
}

//export hsPrxWinOnMessage
func hsPrxWinOnMessage(cJSON *C.char) {
	raw := C.GoString(cJSON)
	var msg struct {
		Type       string `json:"type"`
		Action     string `json:"action"`
		RequestID  string `json:"requestId"`
		Theme      string `json:"theme"`
		Text       string `json:"text"`
		Filename   string `json:"filename"`
		Content    string `json:"content"`
		URL        string `json:"url"`
		Tab        string `json:"tab"`
		Focus      string `json:"focus"`
		Anchor     string `json:"anchor"`
		Height     int    `json:"height"`
		TargetKind string `json:"target_kind"`
		TargetPath string `json:"target_path"`
		Version    string `json:"version"`
		ServerPID  int    `json:"server_pid"`
	}
	if err := json.Unmarshal([]byte(raw), &msg); err != nil {
		return
	}
	kind := msg.Action
	if kind == "" {
		kind = msg.Type
	}
	anchor := msg.Focus
	if anchor == "" {
		anchor = msg.Anchor
	}
	switch kind {
	case "setTheme":
		cT := C.CString(msg.Theme)
		defer C.free(unsafe.Pointer(cT))
		C.hs_prx_win_set_theme(cT)
	case "copyText":
		cTxt := C.CString(msg.Text)
		defer C.free(unsafe.Pointer(cTxt))
		C.hs_prx_win_copy_text(cTxt)
	case "saveFile":
		cReq := C.CString(msg.RequestID)
		cName := C.CString(msg.Filename)
		cBody := C.CString(msg.Content)
		defer C.free(unsafe.Pointer(cReq))
		defer C.free(unsafe.Pointer(cName))
		defer C.free(unsafe.Pointer(cBody))
		C.hs_prx_win_save_file(cReq, cName, cBody)
	case "openExternal":
		cU := C.CString(msg.URL)
		defer C.free(unsafe.Pointer(cU))
		C.hs_prx_win_open_external(cU)
	case "openWindow", "openMainWindow":
		cTab := C.CString(msg.Tab)
		cAnc := C.CString(anchor)
		defer C.free(unsafe.Pointer(cTab))
		defer C.free(unsafe.Pointer(cAnc))
		C.hs_prx_win_show_main_tab(cTab, cAnc)
	case "reloadWindow":
		cTab := C.CString(msg.Tab)
		cAnc := C.CString(anchor)
		defer C.free(unsafe.Pointer(cTab))
		defer C.free(unsafe.Pointer(cAnc))
		C.hs_prx_win_reload_main(cTab, cAnc)
	case "resizePopover":
		if msg.Height > 0 {
			C.hs_prx_win_resize_popover(C.int(msg.Height))
		}
	case "closePopover":
		C.hs_prx_win_hide_popover()
	case "relaunchApp":
		winMu.RLock()
		cb := winOpts.OnAppRestart
		winMu.RUnlock()
		if cb != nil {
			go cb(msg.TargetKind, msg.TargetPath, msg.Version, msg.ServerPID)
		}
	case "quit":
		Quit()
	}
}

//export hsPrxWinPowerEvent
func hsPrxWinPowerEvent(eventType C.int) {
	winMu.RLock()
	opts := winOpts
	winMu.RUnlock()
	if opts.Engine != nil {
		switch int(eventType) {
		case 1:
			opts.Engine.HandleSystemSleep()
		case 2:
			opts.Engine.HandleSystemWake()
		case 3:
			opts.Engine.HandleNetworkPathChanged(true)
		}
		return
	}
	if opts.APIURL != "" {
		go func() {
			ev := "network_online"
			switch int(eventType) {
			case 1:
				ev = "sleep"
			case 2:
				ev = "wake"
			}
			_ = opts.daemonAPIDo(http.MethodPost, "/api/desktop/power-network", map[string]any{"event": ev}, nil)
		}()
	}
}

//export hsPrxWinOnQuit
func hsPrxWinOnQuit() {
	winMu.RLock()
	fn := winOpts.OnQuit
	pipe := winPipeSrv
	winMu.RUnlock()
	if pipe != nil {
		pipe.Close()
	}
	if fn != nil {
		fn()
	}
}

// Unused os import safeguard for future env diagnostics.
var _ = os.Getpid

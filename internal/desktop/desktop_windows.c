//go:build windows && desktop && cgo

#define WIN32_LEAN_AND_MEAN
#define _WIN32_IE 0x0600
#include <windows.h>
#include <objbase.h>
#include <shellapi.h>
#include <commdlg.h>
#include <dwmapi.h>
#include <winsock2.h>
#include <ws2tcpip.h>
#include <iphlpapi.h>
#include <netioapi.h>
#include <stdlib.h>
#include <string.h>
#include <wchar.h>
#include <stdio.h>

#include "desktop_windows.h"

// Go callbacks exported from desktop_windows.go.
extern void hsPrxWinToggleCore(int wantRunning);
extern void hsPrxWinToggleSysProxy(int wantOn);
extern void hsPrxWinToggleTUN(int wantOn);
extern void hsPrxWinSetRoutingMode(char *mode);
extern void hsPrxWinProbeNow(void);
extern void hsPrxWinOnMessage(char *utf8JSON);
extern void hsPrxWinPowerEvent(int eventType); // 1=sleep, 2=wake, 3=net_changed
extern void hsPrxWinOnQuit(void);

#define WM_HS_TRAY_ICON     (WM_APP + 1)
#define WM_HS_UPDATE_TRAY   (WM_APP + 2)
#define WM_HS_SHOW_CRITICAL (WM_APP + 3)
#define WM_HS_SEND_BALLOON  (WM_APP + 4)
#define WM_HS_ACTIVATE      (WM_APP + 5)
#define WM_HS_QUIT          (WM_APP + 6)
#define WM_HS_SET_THEME     (WM_APP + 7)
#define WM_HS_COPY_TEXT     (WM_APP + 8)
#define WM_HS_SAVE_FILE     (WM_APP + 9)
#define WM_HS_OPEN_EXTERNAL (WM_APP + 10)
#define WM_HS_UPDATE_AUTH   (WM_APP + 11)
#define WM_HS_SHOW_TAB       (WM_APP + 12)
#define WM_HS_HIDE_POPOVER   (WM_APP + 13)
#define WM_HS_RESIZE_POPOVER (WM_APP + 14)
#define WM_HS_RELOAD_MAIN    (WM_APP + 15)

#define ID_TRAY_UID          1001
#define IDM_OPEN_WINDOW      2001
#define IDM_OPEN_UPDATE      2002
#define IDM_TOGGLE_CORE      2003
#define IDM_TOGGLE_SYSPROXY  2004
#define IDM_TOGGLE_TUN       2005
#define IDM_PROBE_NOW        2006
#define IDM_ROUTE_BYPASS_CN  2010
#define IDM_ROUTE_WHITELIST  2011
#define IDM_ROUTE_BLACKLIST  2012
#define IDM_QUIT             2099

#define DWMWA_USE_IMMERSIVE_DARK_MODE_ATTR 20
#define DWMWA_WINDOW_CORNER_PREFERENCE_ATTR 33
#define HS_DWMWCP_ROUND 2
#define HS_APP_USER_MODEL_ID L"HSPRX.Desktop"

static const wchar_t *kMainWindowClass    = L"HSPRXMainWindowClass";
static const wchar_t *kPopoverWindowClass = L"HSPRXPopoverWindowClass";

static HINSTANCE g_hinst = NULL;
static HWND g_hwnd = NULL;
static HWND g_popover_hwnd = NULL;
static HsWebViewHost *g_wv_main = NULL;
static HsWebViewHost *g_wv_popover = NULL;
static UINT g_msg_taskbar_created = 0;
static HANDLE g_ip_notify_handle = NULL;

static int g_quitting = 0;
static int g_tray_added = 0;
static int g_dialog_open = 0;
static int g_popover_mode = 0;
static int g_hide_taskbar = 0;
static int g_hide_tray = 0;
static int g_core_running = 0;
static int g_sysproxy_supported = 0;
static int g_sysproxy_active = 0;
static int g_tun_supported = 0;
static int g_tun_active = 0;
static int g_tun_privileged = 0;
static int g_dark_mode = 0;

static char g_badge[32] = "stopped";
static char g_route_mode[32] = "bypass_cn";
static char g_update_latest[64] = "";
static wchar_t g_tooltip[256] = L"HS-PRX";

static wchar_t *g_user_data_dir = NULL;
static wchar_t *g_popover_url = NULL;
static wchar_t *g_expected_host = NULL;
static int      g_expected_port = 0;
static wchar_t *g_desktop_key = NULL;

static HICON g_icon_ok = NULL;
static HICON g_icon_down = NULL;
static HICON g_icon_stopped = NULL;

static wchar_t *utf8_to_wstr(const char *s) {
    if (!s) return NULL;
    int needed = MultiByteToWideChar(CP_UTF8, 0, s, -1, NULL, 0);
    if (needed <= 0) return NULL;
    wchar_t *out = (wchar_t *)calloc((size_t)needed, sizeof(wchar_t));
    if (!out) return NULL;
    MultiByteToWideChar(CP_UTF8, 0, s, -1, out, needed);
    return out;
}

static UINT hs_get_window_dpi(HWND hwnd) {
    typedef UINT (WINAPI *PFN_GetDpiForWindow)(HWND);
    static PFN_GetDpiForWindow fn = NULL;
    static int resolved = 0;
    if (!resolved) {
        resolved = 1;
        HMODULE u32 = GetModuleHandleW(L"user32.dll");
        if (u32) {
            fn = (PFN_GetDpiForWindow)GetProcAddress(u32, "GetDpiForWindow");
        }
    }
    if (fn && hwnd) {
        UINT d = fn(hwnd);
        if (d > 0) return d;
    }
    HDC hdc = GetDC(hwnd);
    UINT dpi = 96;
    if (hdc) {
        int v = GetDeviceCaps(hdc, LOGPIXELSX);
        if (v > 0) dpi = (UINT)v;
        ReleaseDC(hwnd, hdc);
    }
    return dpi;
}

static char *dup_cstr(const char *s) {
    if (!s) return NULL;
    size_t n = strlen(s);
    char *out = (char *)malloc(n + 1);
    if (out) memcpy(out, s, n + 1);
    return out;
}

// Programmatically generates a crisp 32x32 ARGB status tray icon with a distinct geometric shield
// and high-contrast status badge (green=ok, red=down, gray=stopped) so icons never fail to load
// even when running as a standalone binary without external .ico files.
static HICON create_status_icon(COLORREF baseColor, COLORREF dotColor, int showDot) {
    const int size = 32;
    BITMAPV5HEADER bi;
    memset(&bi, 0, sizeof(bi));
    bi.bV5Size = sizeof(bi);
    bi.bV5Width = size;
    bi.bV5Height = -size; // top-down DIB
    bi.bV5Planes = 1;
    bi.bV5BitCount = 32;
    bi.bV5Compression = BI_BITFIELDS;
    bi.bV5RedMask   = 0x00FF0000;
    bi.bV5GreenMask = 0x0000FF00;
    bi.bV5BlueMask  = 0x000000FF;
    bi.bV5AlphaMask = 0xFF000000;

    void *bits = NULL;
    HDC hdc = GetDC(NULL);
    HBITMAP hbmColor = CreateDIBSection(hdc, (BITMAPINFO *)&bi, DIB_RGB_COLORS, &bits, NULL, 0);
    ReleaseDC(NULL, hdc);
    if (!hbmColor || !bits) {
        if (hbmColor) DeleteObject(hbmColor);
        return LoadIconW(NULL, IDI_APPLICATION);
    }
    DWORD *px = (DWORD *)bits;
    memset(px, 0, (size_t)(size * size) * sizeof(DWORD));

    BYTE br = GetRValue(baseColor), bg = GetGValue(baseColor), bb = GetBValue(baseColor);
    BYTE dr = GetRValue(dotColor), dg = GetGValue(dotColor), db = GetBValue(dotColor);

    // Draw rounded square body (padding 2px) with crisp "H" proxy glyph inside.
    for (int y = 2; y < size - 2; y++) {
        for (int x = 2; x < size - 2; x++) {
            int dx = (x < 7) ? (7 - x) : (x > size - 8 ? (x - (size - 8)) : 0);
            int dy = (y < 7) ? (7 - y) : (y > size - 8 ? (y - (size - 8)) : 0);
            if (dx * dx + dy * dy <= 25) {
                px[y * size + x] = (0xFFu << 24) | ((DWORD)br << 16) | ((DWORD)bg << 8) | (DWORD)bb;
            }
        }
    }
    // White stylized 'H' gateway bars.
    for (int y = 9; y <= 22; y++) {
        for (int x = 9; x <= 11; x++) px[y * size + x] = 0xFFFFFFFFu;
        for (int x = 20; x <= 22; x++) px[y * size + x] = 0xFFFFFFFFu;
    }
    for (int y = 14; y <= 17; y++) {
        for (int x = 11; x <= 20; x++) px[y * size + x] = 0xFFFFFFFFu;
    }
    // Bottom-right status indicator dot with dark halo for accessibility.
    if (showDot) {
        int cx = 24, cy = 24;
        for (int y = 16; y < size; y++) {
            for (int x = 16; x < size; x++) {
                int d2 = (x - cx) * (x - cx) + (y - cy) * (y - cy);
                if (d2 <= 25) {
                    px[y * size + x] = (0xFFu << 24) | ((DWORD)dr << 16) | ((DWORD)dg << 8) | (DWORD)db;
                } else if (d2 <= 40) {
                    px[y * size + x] = 0xFF14181Fu;
                }
            }
        }
    }

    HBITMAP hbmMask = CreateBitmap(size, size, 1, 1, NULL);
    ICONINFO ii;
    memset(&ii, 0, sizeof(ii));
    ii.fIcon = TRUE;
    ii.hbmColor = hbmColor;
    ii.hbmMask = hbmMask;
    HICON icon = CreateIconIndirect(&ii);
    DeleteObject(hbmColor);
    DeleteObject(hbmMask);
    return icon ? icon : LoadIconW(NULL, IDI_APPLICATION);
}

static HICON current_tray_icon(void) {
    if (strcmp(g_badge, "ok") == 0) {
        return g_icon_ok ? g_icon_ok : LoadIconW(NULL, IDI_APPLICATION);
    }
    if (strcmp(g_badge, "down") == 0) {
        return g_icon_down ? g_icon_down : LoadIconW(NULL, IDI_ERROR);
    }
    return g_icon_stopped ? g_icon_stopped : LoadIconW(NULL, IDI_APPLICATION);
}

static void apply_dwm_theme(HWND hwnd, int dark) {
    if (!hwnd) return;
    BOOL val = dark ? TRUE : FALSE;
    DwmSetWindowAttribute(hwnd, DWMWA_USE_IMMERSIVE_DARK_MODE_ATTR, &val, sizeof(val));
}

static void apply_dwm_rounded_corners(HWND hwnd) {
    if (!hwnd) return;
    DWORD pref = HS_DWMWCP_ROUND;
    DwmSetWindowAttribute(hwnd, DWMWA_WINDOW_CORNER_PREFERENCE_ATTR, &pref, sizeof(pref));
}

static void register_app_user_model_id(void) {
    typedef HRESULT (WINAPI *PFN_SetCurrentProcessExplicitAppUserModelID)(PCWSTR);
    HMODULE hShell = GetModuleHandleW(L"shell32.dll");
    if (!hShell) hShell = LoadLibraryW(L"shell32.dll");
    if (!hShell) return;
    PFN_SetCurrentProcessExplicitAppUserModelID fn =
        (PFN_SetCurrentProcessExplicitAppUserModelID)GetProcAddress(hShell, "SetCurrentProcessExplicitAppUserModelID");
    if (fn) {
        fn(HS_APP_USER_MODEL_ID);
    }
}

static void sanitize_js_token_w(const char *src, wchar_t *dst, size_t dst_cap) {
    if (!dst || dst_cap == 0) return;
    size_t j = 0;
    if (src) {
        for (size_t i = 0; src[i] != '\0' && j + 1 < dst_cap; i++) {
            unsigned char c = (unsigned char)src[i];
            if ((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
                (c >= '0' && c <= '9') || c == '-' || c == '_') {
                dst[j++] = (wchar_t)c;
            }
        }
    }
    dst[j] = L'\0';
}

static int system_prefers_dark(void) {
    DWORD val = 1, sz = sizeof(val);
    if (RegGetValueW(
            HKEY_CURRENT_USER,
            L"Software\\Microsoft\\Windows\\CurrentVersion\\Themes\\Personalize",
            L"AppsUseLightTheme",
            RRF_RT_REG_DWORD,
            NULL,
            &val,
            &sz) == ERROR_SUCCESS) {
        return val == 0 ? 1 : 0;
    }
    return 0;
}

static void add_or_update_tray_icon(int force_add) {
    if (!g_hwnd) return;
    if (g_hide_tray) {
        if (g_tray_added) {
            NOTIFYICONDATAW nid;
            memset(&nid, 0, sizeof(nid));
            nid.cbSize = sizeof(nid);
            nid.hWnd = g_hwnd;
            nid.uID = ID_TRAY_UID;
            Shell_NotifyIconW(NIM_DELETE, &nid);
            g_tray_added = 0;
        }
        return;
    }
    NOTIFYICONDATAW nid;
    memset(&nid, 0, sizeof(nid));
    nid.cbSize = sizeof(nid);
    nid.hWnd = g_hwnd;
    nid.uID = ID_TRAY_UID;
    nid.uFlags = NIF_MESSAGE | NIF_ICON | NIF_TIP;
    nid.uCallbackMessage = WM_HS_TRAY_ICON;
    nid.hIcon = current_tray_icon();
    wcsncpy(nid.szTip, g_tooltip, (sizeof(nid.szTip) / sizeof(nid.szTip[0])) - 1);
    nid.szTip[(sizeof(nid.szTip) / sizeof(nid.szTip[0])) - 1] = L'\0';

    if (!g_tray_added || force_add) {
        if (Shell_NotifyIconW(NIM_ADD, &nid)) {
            g_tray_added = 1;
            nid.uVersion = NOTIFYICON_VERSION_4;
            Shell_NotifyIconW(NIM_SETVERSION, &nid);
        }
    } else {
        if (!Shell_NotifyIconW(NIM_MODIFY, &nid)) {
            // Taskbar may have restarted; attempt re-add.
            if (Shell_NotifyIconW(NIM_ADD, &nid)) {
                g_tray_added = 1;
                nid.uVersion = NOTIFYICON_VERSION_4;
                Shell_NotifyIconW(NIM_SETVERSION, &nid);
            }
        }
    }
}

static void ensure_window_on_visible_monitor(HWND hwnd) {
    if (!hwnd) return;
    RECT rc;
    if (!GetWindowRect(hwnd, &rc)) return;
    HMONITOR mon = MonitorFromRect(&rc, MONITOR_DEFAULTTONULL);
    if (mon != NULL) {
        return;
    }
    mon = MonitorFromPoint((POINT){0, 0}, MONITOR_DEFAULTTOPRIMARY);
    MONITORINFO mi;
    mi.cbSize = sizeof(mi);
    if (GetMonitorInfoW(mon, &mi)) {
        int w = rc.right - rc.left;
        int h = rc.bottom - rc.top;
        int x = mi.rcWork.left + ((mi.rcWork.right - mi.rcWork.left) - w) / 2;
        int y = mi.rcWork.top + ((mi.rcWork.bottom - mi.rcWork.top) - h) / 2;
        if (x < mi.rcWork.left) x = mi.rcWork.left;
        if (y < mi.rcWork.top) y = mi.rcWork.top;
        SetWindowPos(hwnd, NULL, x, y, 0, 0, SWP_NOSIZE | SWP_NOZORDER | SWP_NOACTIVATE);
    }
}

static void show_main_window(void) {
    if (!g_hwnd) return;
    if (g_popover_hwnd && IsWindowVisible(g_popover_hwnd)) {
        ShowWindow(g_popover_hwnd, SW_HIDE);
        hs_wv2_set_visible(g_wv_popover, 0);
    }
    ensure_window_on_visible_monitor(g_hwnd);
    if (IsIconic(g_hwnd)) {
        ShowWindow(g_hwnd, SW_RESTORE);
    } else {
        ShowWindow(g_hwnd, SW_SHOW);
    }
    hs_wv2_set_visible(g_wv_main, 1);
    SetForegroundWindow(g_hwnd);
    BringWindowToTop(g_hwnd);
}

static void hide_popover_window(void) {
    if (g_popover_hwnd && IsWindowVisible(g_popover_hwnd)) {
        ShowWindow(g_popover_hwnd, SW_HIDE);
        hs_wv2_set_visible(g_wv_popover, 0);
    }
}

static void on_webview_message(const char *utf8_json, void *ctx) {
    (void)ctx;
    if (!utf8_json) return;
    hsPrxWinOnMessage((char *)utf8_json);
}

// V2 taskbar-anchored popover window: positioned cleanly near the notification area above/beside
// the Windows taskbar on the active monitor and automatically hidden on deactivation.
static void toggle_popover_window(void) {
    if (!g_popover_hwnd) {
        return;
    }
    if (IsWindowVisible(g_popover_hwnd)) {
        hide_popover_window();
        return;
    }
    POINT pt;
    GetCursorPos(&pt);
    HMONITOR mon = MonitorFromPoint(pt, MONITOR_DEFAULTTONEAREST);
    MONITORINFO mi;
    mi.cbSize = sizeof(mi);
    if (!GetMonitorInfoW(mon, &mi)) {
        return;
    }
    UINT dpi = hs_get_window_dpi(g_hwnd ? g_hwnd : g_popover_hwnd);
    if (dpi == 0) dpi = 96;
    int w = MulDiv(360, (int)dpi, 96);
    int h = MulDiv(470, (int)dpi, 96);
    int margin = MulDiv(10, (int)dpi, 96);

    int x = pt.x - w / 2;
    int y = mi.rcWork.bottom - h - margin;
    // Detect taskbar edge from monitor vs work area so left/right/top/bottom taskbars anchor cleanly.
    if (mi.rcWork.left > mi.rcMonitor.left) {
        // Taskbar on left
        x = mi.rcWork.left + margin;
        y = pt.y - h / 2;
    } else if (mi.rcWork.right < mi.rcMonitor.right) {
        // Taskbar on right
        x = mi.rcWork.right - w - margin;
        y = pt.y - h / 2;
    } else if (mi.rcWork.top > mi.rcMonitor.top) {
        // Taskbar on top
        y = mi.rcWork.top + margin;
    }
    if (x + w > mi.rcWork.right - margin) x = mi.rcWork.right - w - margin;
    if (x < mi.rcWork.left + margin) x = mi.rcWork.left + margin;
    if (y + h > mi.rcWork.bottom - margin) y = mi.rcWork.bottom - h - margin;
    if (y < mi.rcWork.top + margin) y = mi.rcWork.top + margin;

    apply_dwm_theme(g_popover_hwnd, g_dark_mode);
    apply_dwm_rounded_corners(g_popover_hwnd);

    if (!g_wv_popover && g_popover_url && g_popover_url[0] != L'\0') {
        hs_wv2_create(
            g_popover_hwnd,
            g_user_data_dir,
            g_popover_url,
            g_expected_host,
            g_expected_port,
            g_desktop_key,
            on_webview_message,
            NULL,
            &g_wv_popover
        );
    }
    SetWindowPos(g_popover_hwnd, HWND_TOPMOST, x, y, w, h, SWP_SHOWWINDOW);
    RECT crc;
    GetClientRect(g_popover_hwnd, &crc);
    hs_wv2_resize(g_wv_popover, crc);
    hs_wv2_set_visible(g_wv_popover, 1);
    SetForegroundWindow(g_popover_hwnd);
}

static void show_tray_context_menu(void) {
    if (!g_hwnd) return;
    hide_popover_window();
    HMENU menu = CreatePopupMenu();
    if (!menu) return;

    int winVisible = IsWindowVisible(g_hwnd) && !IsIconic(g_hwnd);
    AppendMenuW(menu, MF_STRING, IDM_OPEN_WINDOW, winVisible ? L"隐藏主界面" : L"展开主界面");

    if (g_update_latest[0] != '\0') {
        wchar_t updLabel[128];
        wchar_t *verW = utf8_to_wstr(g_update_latest);
        _snwprintf(updLabel, 128, L"发现新版本 v%s · 点击升级", verW ? verW : L"");
        updLabel[127] = L'\0';
        free(verW);
        AppendMenuW(menu, MF_STRING, IDM_OPEN_UPDATE, updLabel);
    }

    AppendMenuW(menu, MF_SEPARATOR, 0, NULL);
    AppendMenuW(menu, MF_STRING, IDM_TOGGLE_CORE, g_core_running ? L"停止代理内核" : L"启动代理内核");
    AppendMenuW(menu, MF_STRING, IDM_PROBE_NOW, L"立即检测节点");

    if (g_sysproxy_supported || g_tun_supported) {
        AppendMenuW(menu, MF_SEPARATOR, 0, NULL);
        if (g_sysproxy_supported) {
            UINT spFlags = MF_STRING | (g_sysproxy_active ? MF_CHECKED : MF_UNCHECKED);
            AppendMenuW(menu, spFlags, IDM_TOGGLE_SYSPROXY, L"系统代理自动接管（WinINet）");
        }
        if (g_tun_supported) {
            UINT tunFlags = MF_STRING | (g_tun_active ? MF_CHECKED : MF_UNCHECKED);
            AppendMenuW(menu, tunFlags, IDM_TOGGLE_TUN,
                g_tun_privileged ? L"Wintun TUN 虚拟网卡模式" : L"Wintun TUN 模式（需管理员/系统服务）");
        }
    }

    HMENU routeMenu = CreatePopupMenu();
    if (routeMenu) {
        AppendMenuW(routeMenu, MF_STRING | (strcmp(g_route_mode, "bypass_cn") == 0 ? MF_CHECKED : 0), IDM_ROUTE_BYPASS_CN, L"绕过中国大陆");
        AppendMenuW(routeMenu, MF_STRING | (strcmp(g_route_mode, "whitelist") == 0 ? MF_CHECKED : 0), IDM_ROUTE_WHITELIST, L"白名单模式");
        AppendMenuW(routeMenu, MF_STRING | (strcmp(g_route_mode, "blacklist") == 0 ? MF_CHECKED : 0), IDM_ROUTE_BLACKLIST, L"黑名单模式");
        AppendMenuW(menu, MF_SEPARATOR, 0, NULL);
        AppendMenuW(menu, MF_POPUP, (UINT_PTR)routeMenu, L"分流模式");
    }

    AppendMenuW(menu, MF_SEPARATOR, 0, NULL);
    AppendMenuW(menu, MF_STRING, IDM_QUIT, L"退出 HS-PRX");

    POINT pt;
    GetCursorPos(&pt);
    SetForegroundWindow(g_hwnd);
    UINT cmd = (UINT)TrackPopupMenuEx(menu, TPM_RIGHTALIGN | TPM_BOTTOMALIGN | TPM_RETURNCMD | TPM_LEFTBUTTON, pt.x, pt.y, g_hwnd, NULL);
    PostMessageW(g_hwnd, WM_NULL, 0, 0);
    DestroyMenu(menu);

    switch (cmd) {
    case IDM_OPEN_WINDOW:
        if (winVisible) {
            ShowWindow(g_hwnd, SW_HIDE);
            hs_wv2_set_visible(g_wv_main, 0);
        } else {
            show_main_window();
        }
        break;
    case IDM_OPEN_UPDATE:
        show_main_window();
        hs_wv2_exec_js(g_wv_main, L"if (window.hsprxNavigateTab) window.hsprxNavigateTab('system', 'app-update');");
        break;
    case IDM_TOGGLE_CORE:
        hsPrxWinToggleCore(g_core_running ? 0 : 1);
        break;
    case IDM_TOGGLE_SYSPROXY:
        hsPrxWinToggleSysProxy(g_sysproxy_active ? 0 : 1);
        break;
    case IDM_TOGGLE_TUN:
        if (!g_tun_privileged && !g_tun_active) {
            show_main_window();
            hs_wv2_exec_js(g_wv_main, L"if (window.hsprxNavigateTab) window.hsprxNavigateTab('system', 'win-takeover');");
        } else {
            hsPrxWinToggleTUN(g_tun_active ? 0 : 1);
        }
        break;
    case IDM_PROBE_NOW:
        hsPrxWinProbeNow();
        break;
    case IDM_ROUTE_BYPASS_CN:
        hsPrxWinSetRoutingMode("bypass_cn");
        break;
    case IDM_ROUTE_WHITELIST:
        hsPrxWinSetRoutingMode("whitelist");
        break;
    case IDM_ROUTE_BLACKLIST:
        hsPrxWinSetRoutingMode("blacklist");
        break;
    case IDM_QUIT:
        PostMessageW(g_hwnd, WM_HS_QUIT, 0, 0);
        break;
    }
}

typedef struct {
    char badge[32];
    int core_running;
    wchar_t tooltip[256];
    char route_mode[32];
    char app_update_latest[64];
    int sysproxy_supported;
    int sysproxy_active;
    int tun_supported;
    int tun_active;
    int tun_privileged;
    int popover_mode;
    int hide_taskbar;
    int hide_tray;
} TrayUpdatePayload;

typedef struct {
    wchar_t *title;
    wchar_t *message;
    int urgent;
} NotifyPayload;

typedef struct {
    char *req_id;
    wchar_t *name;
    char *content;
} SaveFilePayload;

typedef struct {
    wchar_t *host;
    int port;
    wchar_t *key;
    wchar_t *url;
    wchar_t *popover_url;
} AuthUpdatePayload;

typedef struct {
    char tab[64];
    char anchor[64];
} ShowTabPayload;

static void do_quit_cleanup(void) {
    if (g_quitting) return;
    g_quitting = 1;
    if (g_ip_notify_handle) {
        CancelMibChangeNotify2(g_ip_notify_handle);
        g_ip_notify_handle = NULL;
    }
    if (g_tray_added && g_hwnd) {
        NOTIFYICONDATAW nid;
        memset(&nid, 0, sizeof(nid));
        nid.cbSize = sizeof(nid);
        nid.hWnd = g_hwnd;
        nid.uID = ID_TRAY_UID;
        Shell_NotifyIconW(NIM_DELETE, &nid);
        g_tray_added = 0;
    }
    if (g_wv_popover) {
        hs_wv2_destroy(g_wv_popover);
        g_wv_popover = NULL;
    }
    if (g_wv_main) {
        hs_wv2_destroy(g_wv_main);
        g_wv_main = NULL;
    }
    hsPrxWinOnQuit();
    if (g_popover_hwnd) {
        DestroyWindow(g_popover_hwnd);
        g_popover_hwnd = NULL;
    }
    if (g_hwnd) {
        DestroyWindow(g_hwnd);
        g_hwnd = NULL;
    }
    PostQuitMessage(0);
}

static void NETIOAPI_API_ on_ip_interface_change(PVOID ctx, PMIB_IPINTERFACE_ROW row, MIB_NOTIFICATION_TYPE ntype) {
    (void)ctx; (void)row; (void)ntype;
    if (!g_quitting) {
        hsPrxWinPowerEvent(3);
    }
}

static LRESULT CALLBACK popover_wnd_proc(HWND hwnd, UINT msg, WPARAM wParam, LPARAM lParam) {
    switch (msg) {
    case WM_SIZE:
        if (g_wv_popover) {
            RECT rc;
            GetClientRect(hwnd, &rc);
            hs_wv2_resize(g_wv_popover, rc);
        }
        return 0;
    case WM_ACTIVATE:
        if (LOWORD(wParam) == WA_INACTIVE) {
            hide_popover_window();
        }
        return 0;
    case WM_KEYDOWN:
        if (wParam == VK_ESCAPE) {
            hide_popover_window();
            return 0;
        }
        break;
    case WM_CLOSE:
        hide_popover_window();
        return 0;
    }
    return DefWindowProcW(hwnd, msg, wParam, lParam);
}

static LRESULT CALLBACK main_wnd_proc(HWND hwnd, UINT msg, WPARAM wParam, LPARAM lParam) {
    if (g_msg_taskbar_created != 0 && msg == g_msg_taskbar_created) {
        // Windows Explorer restarted: rebuild system tray icon immediately.
        add_or_update_tray_icon(1);
        return 0;
    }
    switch (msg) {
    case WM_SIZE:
        if (g_wv_main) {
            RECT rc;
            GetClientRect(hwnd, &rc);
            hs_wv2_resize(g_wv_main, rc);
        }
        return 0;

    case WM_DPICHANGED: {
        const RECT *suggested = (const RECT *)lParam;
        if (suggested) {
            SetWindowPos(
                hwnd, NULL,
                suggested->left, suggested->top,
                suggested->right - suggested->left,
                suggested->bottom - suggested->top,
                SWP_NOZORDER | SWP_NOACTIVATE
            );
        }
        return 0;
    }

    case WM_CLOSE:
        if (g_quitting) {
            DestroyWindow(hwnd);
            return 0;
        }
        // Only hide to system tray when tray icon is actually visible & registered;
        // otherwise keep window closable cleanly so the app never becomes unreachable.
        if (!g_hide_tray && g_tray_added) {
            ShowWindow(hwnd, SW_HIDE);
            hs_wv2_set_visible(g_wv_main, 0);
            return 0;
        }
        do_quit_cleanup();
        return 0;

    case WM_QUERYENDSESSION:
        return TRUE;

    case WM_ENDSESSION:
        if (wParam) {
            do_quit_cleanup();
        }
        return 0;

    case WM_POWERBROADCAST:
        if (wParam == PBT_APMSUSPEND) {
            hsPrxWinPowerEvent(1);
        } else if (wParam == PBT_APMRESUMEAUTOMATIC || wParam == PBT_APMRESUMESUSPEND) {
            hsPrxWinPowerEvent(2);
        }
        return TRUE;

    case WM_HS_TRAY_ICON: {
        UINT ev = LOWORD(lParam);
        if (ev == WM_LBUTTONUP || ev == NIN_SELECT || ev == NIN_KEYSELECT) {
            if (g_popover_mode && g_popover_hwnd) {
                toggle_popover_window();
            } else {
                show_main_window();
            }
        } else if (ev == WM_LBUTTONDBLCLK) {
            show_main_window();
        } else if (ev == WM_RBUTTONUP || ev == WM_CONTEXTMENU) {
            show_tray_context_menu();
        } else if (ev == NIN_BALLOONUSERCLICK) {
            show_main_window();
        }
        return 0;
    }

    case WM_HS_UPDATE_TRAY: {
        TrayUpdatePayload *p = (TrayUpdatePayload *)lParam;
        if (p) {
            strncpy(g_badge, p->badge, sizeof(g_badge) - 1);
            g_core_running = p->core_running;
            wcsncpy(g_tooltip, p->tooltip, (sizeof(g_tooltip) / sizeof(g_tooltip[0])) - 1);
            strncpy(g_route_mode, p->route_mode, sizeof(g_route_mode) - 1);
            strncpy(g_update_latest, p->app_update_latest, sizeof(g_update_latest) - 1);
            g_sysproxy_supported = p->sysproxy_supported;
            g_sysproxy_active = p->sysproxy_active;
            g_tun_supported = p->tun_supported;
            g_tun_active = p->tun_active;
            g_tun_privileged = p->tun_privileged;
            g_popover_mode = p->popover_mode;
            g_hide_taskbar = p->hide_taskbar;
            g_hide_tray = p->hide_tray;
            if (g_hide_tray) {
                show_main_window();
            }
            add_or_update_tray_icon(0);
            free(p);
        }
        return 0;
    }

    case WM_HS_SHOW_CRITICAL: {
        NotifyPayload *p = (NotifyPayload *)lParam;
        if (p) {
            if (!g_dialog_open && !g_quitting) {
                g_dialog_open = 1;
                MessageBoxW(
                    IsWindowVisible(hwnd) ? hwnd : NULL,
                    p->message ? p->message : L"",
                    p->title ? p->title : L"HS-PRX 严重告警",
                    MB_ICONERROR | MB_OK | MB_SETFOREGROUND
                );
                g_dialog_open = 0;
            }
            free(p->title);
            free(p->message);
            free(p);
        }
        return 0;
    }

    case WM_HS_SEND_BALLOON: {
        NotifyPayload *p = (NotifyPayload *)lParam;
        if (p) {
            if (g_tray_added && !g_hide_tray && !g_quitting) {
                NOTIFYICONDATAW nid;
                memset(&nid, 0, sizeof(nid));
                nid.cbSize = sizeof(nid);
                nid.hWnd = hwnd;
                nid.uID = ID_TRAY_UID;
                nid.uFlags = NIF_INFO;
                if (p->urgent) {
                    nid.dwInfoFlags = NIIF_ERROR | NIIF_RESPECT_QUIET_TIME;
                } else {
                    nid.dwInfoFlags = NIIF_USER | NIIF_LARGE_ICON | NIIF_RESPECT_QUIET_TIME;
                    nid.hBalloonIcon = current_tray_icon();
                }
                if (p->title) wcsncpy(nid.szInfoTitle, p->title, 63);
                if (p->message) wcsncpy(nid.szInfo, p->message, 255);
                Shell_NotifyIconW(NIM_MODIFY, &nid);
            }
            free(p->title);
            free(p->message);
            free(p);
        }
        return 0;
    }

    case WM_HS_ACTIVATE:
        show_main_window();
        return 0;

    case WM_HS_HIDE_POPOVER:
        hide_popover_window();
        return 0;

    case WM_HS_RESIZE_POPOVER: {
        int cssH = (int)wParam;
        if (g_popover_hwnd && cssH > 120 && cssH < 900) {
            UINT dpi = hs_get_window_dpi(g_popover_hwnd);
            int newH = MulDiv(cssH, (int)dpi, 96);
            RECT cur;
            if (GetWindowRect(g_popover_hwnd, &cur)) {
                int w = cur.right - cur.left;
                HMONITOR mon = MonitorFromRect(&cur, MONITOR_DEFAULTTONEAREST);
                MONITORINFO mi;
                mi.cbSize = sizeof(mi);
                int y = cur.bottom - newH;
                if (GetMonitorInfoW(mon, &mi)) {
                    int margin = MulDiv(10, (int)dpi, 96);
                    if (y < mi.rcWork.top + margin) y = mi.rcWork.top + margin;
                    if (y + newH > mi.rcWork.bottom - margin) {
                        newH = (mi.rcWork.bottom - margin) - y;
                    }
                }
                SetWindowPos(g_popover_hwnd, HWND_TOPMOST, cur.left, y, w, newH, SWP_NOACTIVATE);
                RECT crc;
                GetClientRect(g_popover_hwnd, &crc);
                hs_wv2_resize(g_wv_popover, crc);
            }
        }
        return 0;
    }

    case WM_HS_RELOAD_MAIN: {
        ShowTabPayload *p = (ShowTabPayload *)lParam;
        if (g_wv_main) {
            hs_wv2_exec_js(g_wv_main, L"window.location.reload();");
        }
        if (p) {
            free(p);
        }
        return 0;
    }

    case WM_HS_SHOW_TAB: {
        ShowTabPayload *p = (ShowTabPayload *)lParam;
        if (p) {
            show_main_window();
            wchar_t tabSafe[64];
            wchar_t ancSafe[64];
            sanitize_js_token_w(p->tab, tabSafe, 64);
            sanitize_js_token_w(p->anchor, ancSafe, 64);
            wchar_t script[256];
            _snwprintf(script, 256,
                L"if (window.hsprxNavigateTab) window.hsprxNavigateTab('%ls', '%ls');",
                tabSafe[0] ? tabSafe : L"ports", ancSafe);
            script[255] = L'\0';
            hs_wv2_exec_js(g_wv_main, script);
            free(p);
        }
        return 0;
    }

    case WM_HS_SET_THEME: {
        char *theme = (char *)lParam;
        if (theme) {
            if (strcmp(theme, "dark") == 0) {
                g_dark_mode = 1;
            } else if (strcmp(theme, "light") == 0) {
                g_dark_mode = 0;
            } else {
                g_dark_mode = system_prefers_dark();
            }
            apply_dwm_theme(hwnd, g_dark_mode);
            if (g_popover_hwnd) apply_dwm_theme(g_popover_hwnd, g_dark_mode);
            free(theme);
        }
        return 0;
    }

    case WM_HS_COPY_TEXT: {
        wchar_t *wtxt = (wchar_t *)lParam;
        if (wtxt) {
            if (OpenClipboard(hwnd)) {
                EmptyClipboard();
                size_t bytes = (wcslen(wtxt) + 1) * sizeof(wchar_t);
                HGLOBAL hMem = GlobalAlloc(GMEM_MOVEABLE, bytes);
                if (hMem) {
                    void *dst = GlobalLock(hMem);
                    if (dst) {
                        memcpy(dst, wtxt, bytes);
                        GlobalUnlock(hMem);
                        SetClipboardData(CF_UNICODETEXT, hMem);
                    } else {
                        GlobalFree(hMem);
                    }
                }
                CloseClipboard();
            }
            free(wtxt);
        }
        return 0;
    }

    case WM_HS_SAVE_FILE: {
        SaveFilePayload *p = (SaveFilePayload *)lParam;
        if (p) {
            wchar_t fileBuf[MAX_PATH * 2];
            memset(fileBuf, 0, sizeof(fileBuf));
            if (p->name) {
                wcsncpy(fileBuf, p->name, (sizeof(fileBuf) / sizeof(fileBuf[0])) - 1);
            }
            OPENFILENAMEW ofn;
            memset(&ofn, 0, sizeof(ofn));
            ofn.lStructSize = sizeof(ofn);
            ofn.hwndOwner = hwnd;
            ofn.lpstrFilter = L"JSON 文件 (*.json)\0*.json\0所有文件 (*.*)\0*.*\0";
            ofn.lpstrFile = fileBuf;
            ofn.nMaxFile = (DWORD)(sizeof(fileBuf) / sizeof(fileBuf[0]));
            ofn.Flags = OFN_OVERWRITEPROMPT | OFN_PATHMUSTEXIST;
            const wchar_t *saveStatus = L"cancelled";
            if (GetSaveFileNameW(&ofn) && p->content) {
                HANDLE hf = CreateFileW(fileBuf, GENERIC_WRITE, 0, NULL, CREATE_ALWAYS, FILE_ATTRIBUTE_NORMAL, NULL);
                if (hf != INVALID_HANDLE_VALUE) {
                    DWORD written = 0;
                    if (WriteFile(hf, p->content, (DWORD)strlen(p->content), &written, NULL)) {
                        saveStatus = L"saved";
                    } else {
                        saveStatus = L"error";
                    }
                    CloseHandle(hf);
                } else {
                    saveStatus = L"error";
                }
            }
            if (p->req_id && p->req_id[0] != '\0' && g_wv_main) {
                wchar_t reqSafe[128];
                sanitize_js_token_w(p->req_id, reqSafe, 128);
                if (reqSafe[0] != L'\0') {
                    wchar_t cb[512];
                    _snwprintf(cb, 512,
                        L"if (window.hsprxOnNativeFileSaved) window.hsprxOnNativeFileSaved('%ls','%ls','');",
                        reqSafe, saveStatus);
                    cb[511] = L'\0';
                    hs_wv2_exec_js(g_wv_main, cb);
                }
            }
            free(p->req_id);
            free(p->name);
            free(p->content);
            free(p);
        }
        return 0;
    }

    case WM_HS_OPEN_EXTERNAL: {
        wchar_t *urlW = (wchar_t *)lParam;
        if (urlW) {
            if (_wcsnicmp(urlW, L"https://", 8) == 0) {
                ShellExecuteW(NULL, L"open", urlW, NULL, NULL, SW_SHOWNORMAL);
            }
            free(urlW);
        }
        return 0;
    }

    case WM_HS_UPDATE_AUTH: {
        AuthUpdatePayload *p = (AuthUpdatePayload *)lParam;
        if (p) {
            free(g_expected_host);
            free(g_desktop_key);
            g_expected_host = p->host;
            g_expected_port = p->port;
            g_desktop_key = p->key;
            hs_wv2_update_auth(g_wv_main, g_expected_host, g_expected_port, g_desktop_key);
            if (p->url && p->url[0] != L'\0') {
                hs_wv2_navigate(g_wv_main, p->url);
            }
            if (p->popover_url && p->popover_url[0] != L'\0') {
                free(g_popover_url);
                g_popover_url = p->popover_url;
                p->popover_url = NULL;
                if (g_wv_popover) {
                    hs_wv2_update_auth(g_wv_popover, g_expected_host, g_expected_port, g_desktop_key);
                    hs_wv2_navigate(g_wv_popover, g_popover_url);
                }
            }
            free(p->url);
            free(p->popover_url);
            free(p);
        }
        return 0;
    }

    case WM_HS_QUIT:
        do_quit_cleanup();
        return 0;
    }
    return DefWindowProcW(hwnd, msg, wParam, lParam);
}

int hs_prx_win_run(
    const char *url,
    const char *popover_url,
    const char *title,
    const char *user_data_dir,
    const char *expected_host,
    int expected_port,
    const char *desktop_key,
    int minimized,
    int popover_mode,
    int hide_taskbar,
    int hide_tray
) {
    register_app_user_model_id();
    HRESULT hr = CoInitializeEx(NULL, COINIT_APARTMENTTHREADED);
    int did_com = SUCCEEDED(hr);

    if (!hs_wv2_is_runtime_available()) {
        hs_wv2_show_missing_runtime_dialog(NULL);
        if (did_com) CoUninitialize();
        return -2;
    }

    g_hinst = GetModuleHandleW(NULL);
    g_quitting = 0;
    g_popover_mode = popover_mode;
    g_hide_taskbar = hide_taskbar;
    g_hide_tray = hide_tray;
    g_dark_mode = system_prefers_dark();
    g_msg_taskbar_created = RegisterWindowMessageW(L"TaskbarCreated");

    g_user_data_dir = utf8_to_wstr(user_data_dir);
    g_popover_url = utf8_to_wstr(popover_url);
    g_expected_host = utf8_to_wstr(expected_host);
    g_expected_port = expected_port;
    g_desktop_key = utf8_to_wstr(desktop_key);

    g_icon_ok = create_status_icon(RGB(28, 126, 214), RGB(47, 158, 68), 1);
    g_icon_down = create_status_icon(RGB(28, 126, 214), RGB(224, 49, 49), 1);
    g_icon_stopped = create_status_icon(RGB(108, 117, 125), RGB(173, 181, 189), 0);

    WNDCLASSEXW wc;
    memset(&wc, 0, sizeof(wc));
    wc.cbSize = sizeof(wc);
    wc.style = CS_HREDRAW | CS_VREDRAW;
    wc.lpfnWndProc = main_wnd_proc;
    wc.hInstance = g_hinst;
    wc.hIcon = g_icon_ok;
    wc.hCursor = LoadCursorW(NULL, IDC_ARROW);
    wc.hbrBackground = (HBRUSH)(COLOR_WINDOW + 1);
    wc.lpszClassName = kMainWindowClass;
    RegisterClassExW(&wc);

    WNDCLASSEXW pwc;
    memset(&pwc, 0, sizeof(pwc));
    pwc.cbSize = sizeof(pwc);
    pwc.style = CS_HREDRAW | CS_VREDRAW;
    pwc.lpfnWndProc = popover_wnd_proc;
    pwc.hInstance = g_hinst;
    pwc.hCursor = LoadCursorW(NULL, IDC_ARROW);
    pwc.hbrBackground = (HBRUSH)(COLOR_WINDOW + 1);
    pwc.lpszClassName = kPopoverWindowClass;
    RegisterClassExW(&pwc);

    wchar_t *titleW = utf8_to_wstr(title ? title : "HS-PRX");
    wchar_t *urlW = utf8_to_wstr(url ? url : "");

    g_hwnd = CreateWindowExW(
        0,
        kMainWindowClass,
        titleW ? titleW : L"HS-PRX",
        WS_OVERLAPPEDWINDOW,
        CW_USEDEFAULT, CW_USEDEFAULT,
        1020, 700,
        NULL, NULL, g_hinst, NULL
    );
    free(titleW);
    if (!g_hwnd) {
        free(urlW);
        if (did_com) CoUninitialize();
        return -1;
    }

    // Center window on primary monitor and scale to window DPI.
    UINT dpi = hs_get_window_dpi(g_hwnd);
    if (dpi == 0) dpi = 96;
    int initW = MulDiv(1020, (int)dpi, 96);
    int initH = MulDiv(700, (int)dpi, 96);
    HMONITOR mon = MonitorFromWindow(g_hwnd, MONITOR_DEFAULTTOPRIMARY);
    MONITORINFO mi;
    mi.cbSize = sizeof(mi);
    if (GetMonitorInfoW(mon, &mi)) {
        int x = mi.rcWork.left + ((mi.rcWork.right - mi.rcWork.left) - initW) / 2;
        int y = mi.rcWork.top + ((mi.rcWork.bottom - mi.rcWork.top) - initH) / 2;
        SetWindowPos(g_hwnd, NULL, x, y, initW, initH, SWP_NOZORDER | SWP_NOACTIVATE);
    }
    apply_dwm_theme(g_hwnd, g_dark_mode);

    // Create hidden V2 taskbar-anchored popover host window.
    g_popover_hwnd = CreateWindowExW(
        WS_EX_TOOLWINDOW | WS_EX_TOPMOST,
        kPopoverWindowClass,
        L"HS-PRX",
        WS_POPUP | WS_BORDER,
        0, 0, MulDiv(360, (int)dpi, 96), MulDiv(470, (int)dpi, 96),
        g_hwnd, NULL, g_hinst, NULL
    );
    if (g_popover_hwnd) {
        apply_dwm_theme(g_popover_hwnd, g_dark_mode);
    }

    add_or_update_tray_icon(1);
    if (!minimized || g_hide_tray || !g_tray_added) {
        ShowWindow(g_hwnd, SW_SHOW);
        UpdateWindow(g_hwnd);
    }

    if (!hs_wv2_create(
            g_hwnd,
            g_user_data_dir,
            urlW,
            g_expected_host,
            g_expected_port,
            g_desktop_key,
            on_webview_message,
            NULL,
            &g_wv_main)) {
        free(urlW);
        do_quit_cleanup();
        if (did_com) CoUninitialize();
        return -3;
    }
    free(urlW);

    NotifyIpInterfaceChange(AF_UNSPEC, on_ip_interface_change, NULL, FALSE, &g_ip_notify_handle);

    MSG msg;
    while (GetMessageW(&msg, NULL, 0, 0) > 0) {
        TranslateMessage(&msg);
        DispatchMessageW(&msg);
    }

    if (g_icon_ok) DestroyIcon(g_icon_ok);
    if (g_icon_down) DestroyIcon(g_icon_down);
    if (g_icon_stopped) DestroyIcon(g_icon_stopped);
    free(g_user_data_dir); g_user_data_dir = NULL;
    free(g_popover_url); g_popover_url = NULL;
    free(g_expected_host); g_expected_host = NULL;
    free(g_desktop_key); g_desktop_key = NULL;

    if (did_com) CoUninitialize();
    return 0;
}

void hs_prx_win_update_auth(const char *expected_host, int expected_port, const char *desktop_key, const char *fresh_url, const char *fresh_popover_url) {
    if (!g_hwnd) return;
    AuthUpdatePayload *p = (AuthUpdatePayload *)calloc(1, sizeof(AuthUpdatePayload));
    if (!p) return;
    p->host = utf8_to_wstr(expected_host);
    p->port = expected_port;
    p->key = utf8_to_wstr(desktop_key);
    p->url = utf8_to_wstr(fresh_url);
    p->popover_url = utf8_to_wstr(fresh_popover_url);
    if (!PostMessageW(g_hwnd, WM_HS_UPDATE_AUTH, 0, (LPARAM)p)) {
        free(p->host); free(p->key); free(p->url); free(p->popover_url); free(p);
    }
}

void hs_prx_win_update_tray(
    const char *badge,
    int core_running,
    const char *tooltip,
    const char *route_mode,
    const char *app_update_latest,
    int sysproxy_supported,
    int sysproxy_active,
    int tun_supported,
    int tun_active,
    int tun_privileged,
    int popover_mode,
    int hide_taskbar,
    int hide_tray
) {
    if (!g_hwnd) return;
    TrayUpdatePayload *p = (TrayUpdatePayload *)calloc(1, sizeof(TrayUpdatePayload));
    if (!p) return;
    if (badge) strncpy(p->badge, badge, sizeof(p->badge) - 1);
    p->core_running = core_running;
    if (tooltip) {
        wchar_t *tw = utf8_to_wstr(tooltip);
        if (tw) {
            wcsncpy(p->tooltip, tw, (sizeof(p->tooltip) / sizeof(p->tooltip[0])) - 1);
            free(tw);
        }
    }
    if (route_mode) strncpy(p->route_mode, route_mode, sizeof(p->route_mode) - 1);
    if (app_update_latest) strncpy(p->app_update_latest, app_update_latest, sizeof(p->app_update_latest) - 1);
    p->sysproxy_supported = sysproxy_supported;
    p->sysproxy_active = sysproxy_active;
    p->tun_supported = tun_supported;
    p->tun_active = tun_active;
    p->tun_privileged = tun_privileged;
    p->popover_mode = popover_mode;
    p->hide_taskbar = hide_taskbar;
    p->hide_tray = hide_tray;
    if (!PostMessageW(g_hwnd, WM_HS_UPDATE_TRAY, 0, (LPARAM)p)) {
        free(p);
    }
}

void hs_prx_win_show_critical(const char *title, const char *message) {
    if (!g_hwnd) return;
    NotifyPayload *p = (NotifyPayload *)calloc(1, sizeof(NotifyPayload));
    if (!p) return;
    p->title = utf8_to_wstr(title);
    p->message = utf8_to_wstr(message);
    if (!PostMessageW(g_hwnd, WM_HS_SHOW_CRITICAL, 0, (LPARAM)p)) {
        free(p->title); free(p->message); free(p);
    }
}

int hs_prx_win_send_balloon(const char *title, const char *message, int urgent) {
    if (!g_hwnd) return 0;
    NotifyPayload *p = (NotifyPayload *)calloc(1, sizeof(NotifyPayload));
    if (!p) return 0;
    p->title = utf8_to_wstr(title);
    p->message = utf8_to_wstr(message);
    p->urgent = urgent;
    if (!PostMessageW(g_hwnd, WM_HS_SEND_BALLOON, 0, (LPARAM)p)) {
        free(p->title); free(p->message); free(p);
        return 0;
    }
    return 1;
}

void hs_prx_win_set_theme(const char *theme) {
    if (!g_hwnd || !theme) return;
    char *copy = dup_cstr(theme);
    if (copy && !PostMessageW(g_hwnd, WM_HS_SET_THEME, 0, (LPARAM)copy)) {
        free(copy);
    }
}

void hs_prx_win_copy_text(const char *utf8_text) {
    if (!g_hwnd || !utf8_text) return;
    wchar_t *w = utf8_to_wstr(utf8_text);
    if (w && !PostMessageW(g_hwnd, WM_HS_COPY_TEXT, 0, (LPARAM)w)) {
        free(w);
    }
}

void hs_prx_win_save_file(const char *req_id, const char *suggested_name, const char *utf8_content) {
    if (!g_hwnd) return;
    SaveFilePayload *p = (SaveFilePayload *)calloc(1, sizeof(SaveFilePayload));
    if (!p) return;
    p->req_id = dup_cstr(req_id ? req_id : "");
    p->name = utf8_to_wstr(suggested_name ? suggested_name : "hs-prx-backup.json");
    p->content = dup_cstr(utf8_content ? utf8_content : "");
    if (!PostMessageW(g_hwnd, WM_HS_SAVE_FILE, 0, (LPARAM)p)) {
        free(p->req_id); free(p->name); free(p->content); free(p);
    }
}

void hs_prx_win_open_external(const char *url) {
    if (!g_hwnd || !url) return;
    wchar_t *w = utf8_to_wstr(url);
    if (w && !PostMessageW(g_hwnd, WM_HS_OPEN_EXTERNAL, 0, (LPARAM)w)) {
        free(w);
    }
}

void hs_prx_win_activate(void) {
    if (g_hwnd) PostMessageW(g_hwnd, WM_HS_ACTIVATE, 0, 0);
}

void hs_prx_win_show_main_tab(const char *tab, const char *anchor) {
    if (!g_hwnd) return;
    ShowTabPayload *p = (ShowTabPayload *)calloc(1, sizeof(ShowTabPayload));
    if (!p) return;
    if (tab) strncpy(p->tab, tab, sizeof(p->tab) - 1);
    if (anchor) strncpy(p->anchor, anchor, sizeof(p->anchor) - 1);
    if (!PostMessageW(g_hwnd, WM_HS_SHOW_TAB, 0, (LPARAM)p)) {
        free(p);
    }
}

void hs_prx_win_resize_popover(int height_css) {
    if (g_hwnd) PostMessageW(g_hwnd, WM_HS_RESIZE_POPOVER, (WPARAM)height_css, 0);
}

void hs_prx_win_reload_main(const char *tab, const char *anchor) {
    if (!g_hwnd) return;
    ShowTabPayload *p = (ShowTabPayload *)calloc(1, sizeof(ShowTabPayload));
    if (!p) return;
    if (tab) strncpy(p->tab, tab, sizeof(p->tab) - 1);
    if (anchor) strncpy(p->anchor, anchor, sizeof(p->anchor) - 1);
    if (!PostMessageW(g_hwnd, WM_HS_RELOAD_MAIN, 0, (LPARAM)p)) {
        free(p);
    }
}

void hs_prx_win_hide_popover(void) {
    if (g_hwnd) PostMessageW(g_hwnd, WM_HS_HIDE_POPOVER, 0, 0);
}

void hs_prx_win_quit(void) {
    if (g_hwnd) PostMessageW(g_hwnd, WM_HS_QUIT, 0, 0);
}

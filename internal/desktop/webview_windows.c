//go:build windows && desktop && cgo

#ifndef COBJMACROS
#define COBJMACROS
#endif
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#include <windows.h>
#include <objbase.h>
#include <shellapi.h>
#include <shlwapi.h>
#include <stdlib.h>
#include <string.h>
#include <wchar.h>
#include <stdio.h>

#include "WebView2.h"
#include "desktop_windows.h"

// Function pointer signatures exported by official Microsoft WebView2Loader.dll.
typedef HRESULT (STDAPICALLTYPE *PFN_CreateCoreWebView2EnvironmentWithOptions)(
    PCWSTR browserExecutableFolder,
    PCWSTR userDataFolder,
    ICoreWebView2EnvironmentOptions *environmentOptions,
    ICoreWebView2CreateCoreWebView2EnvironmentCompletedHandler *environmentCreatedHandler
);
typedef HRESULT (STDAPICALLTYPE *PFN_GetAvailableCoreWebView2BrowserVersionString)(
    PCWSTR browserExecutableFolder,
    LPWSTR *versionInfo
);

static HMODULE g_wv2_dll = NULL;
static PFN_CreateCoreWebView2EnvironmentWithOptions g_fn_create_env = NULL;
static PFN_GetAvailableCoreWebView2BrowserVersionString g_fn_get_ver = NULL;

// Load WebView2Loader.dll strictly from the exact directory of our running executable
// (never searching CWD or arbitrary PATH entries to prevent DLL hijacking).
static int ensure_wv2_loader(void) {
    if (g_fn_create_env != NULL) {
        return 1;
    }
    wchar_t exePath[MAX_PATH * 2];
    DWORD n = GetModuleFileNameW(NULL, exePath, (DWORD)(sizeof(exePath) / sizeof(exePath[0])));
    if (n == 0 || n >= sizeof(exePath) / sizeof(exePath[0])) {
        return 0;
    }
    wchar_t *slash = wcsrchr(exePath, L'\\');
    if (!slash) {
        return 0;
    }
    *(slash + 1) = L'\0';
    wchar_t dllPath[MAX_PATH * 2 + 64];
    _snwprintf(dllPath, sizeof(dllPath) / sizeof(dllPath[0]), L"%sWebView2Loader.dll", exePath);
    dllPath[(sizeof(dllPath) / sizeof(dllPath[0])) - 1] = L'\0';

    g_wv2_dll = LoadLibraryExW(dllPath, NULL, LOAD_WITH_ALTERED_SEARCH_PATH);
    if (!g_wv2_dll) {
        return 0;
    }
    g_fn_create_env = (PFN_CreateCoreWebView2EnvironmentWithOptions)
        GetProcAddress(g_wv2_dll, "CreateCoreWebView2EnvironmentWithOptions");
    g_fn_get_ver = (PFN_GetAvailableCoreWebView2BrowserVersionString)
        GetProcAddress(g_wv2_dll, "GetAvailableCoreWebView2BrowserVersionString");
    return g_fn_create_env != NULL;
}

int hs_wv2_is_runtime_available(void) {
    if (!ensure_wv2_loader() || !g_fn_get_ver) {
        return 0;
    }
    LPWSTR ver = NULL;
    HRESULT hr = g_fn_get_ver(NULL, &ver);
    if (SUCCEEDED(hr) && ver && ver[0] != L'\0') {
        CoTaskMemFree(ver);
        return 1;
    }
    if (ver) {
        CoTaskMemFree(ver);
    }
    return 0;
}

void hs_wv2_show_missing_runtime_dialog(HWND owner) {
    int res = MessageBoxW(
        owner,
        L"未检测到 Microsoft Edge WebView2 运行时组件，桌面图形界面暂时无法启动。\n\n"
        L"说明：\n"
        L"• Windows 11 与新版 Windows 10 通常已预装此组件；LTSC / 精简版系统需单独安装微软官方 Evergreen WebView2 Runtime。\n"
        L"• 命令行与后台代理服务（hs-prx.exe）不受此影响。\n\n"
        L"是否立即打开微软官方 WebView2 下载页面？",
        L"HS-PRX · 需要 WebView2 运行时",
        MB_ICONWARNING | MB_YESNO | MB_SETFOREGROUND
    );
    if (res == IDYES) {
        ShellExecuteW(NULL, L"open", L"https://developer.microsoft.com/microsoft-edge/webview2/", NULL, NULL, SW_SHOWNORMAL);
    }
}

static wchar_t *dup_wstr(const wchar_t *s) {
    if (!s) return NULL;
    size_t len = wcslen(s);
    wchar_t *out = (wchar_t *)calloc(len + 1, sizeof(wchar_t));
    if (out) {
        memcpy(out, s, (len + 1) * sizeof(wchar_t));
    }
    return out;
}

static char *wstr_to_utf8(const wchar_t *w) {
    if (!w) return NULL;
    int needed = WideCharToMultiByte(CP_UTF8, 0, w, -1, NULL, 0, NULL, NULL);
    if (needed <= 0) return NULL;
    char *out = (char *)malloc((size_t)needed);
    if (!out) return NULL;
    WideCharToMultiByte(CP_UTF8, 0, w, -1, out, needed, NULL, NULL);
    return out;
}

// Strict exact-origin verification: scheme MUST be "http", host MUST match expected_host
// (127.0.0.1), and port MUST match expected_port. Prevents any key leakage to other ports/hosts.
static int uri_matches_trusted_origin(const wchar_t *uri, const wchar_t *expected_host, int expected_port) {
    if (!uri || !expected_host || expected_port <= 0) {
        return 0;
    }
    const wchar_t *prefix = L"http://";
    size_t plen = 7;
    if (_wcsnicmp(uri, prefix, plen) != 0) {
        return 0;
    }
    const wchar_t *p = uri + plen;
    // Reject userinfo ("user@host") in authority.
    const wchar_t *auth_end = p;
    while (*auth_end && *auth_end != L'/' && *auth_end != L'?' && *auth_end != L'#') {
        if (*auth_end == L'@') {
            return 0;
        }
        auth_end++;
    }
    // Find host:port split.
    const wchar_t *colon = NULL;
    if (*p == L'[') {
        const wchar_t *rb = wcschr(p, L']');
        if (!rb || rb >= auth_end) return 0;
        if (rb + 1 < auth_end && *(rb + 1) == L':') {
            colon = rb + 1;
        }
    } else {
        for (const wchar_t *q = p; q < auth_end; q++) {
            if (*q == L':') {
                colon = q;
                break;
            }
        }
    }
    if (!colon || colon + 1 >= auth_end) {
        return 0;
    }
    size_t host_len = (size_t)(colon - p);
    size_t exp_len = wcslen(expected_host);
    if (host_len != exp_len || _wcsnicmp(p, expected_host, host_len) != 0) {
        return 0;
    }
    int port = 0;
    for (const wchar_t *q = colon + 1; q < auth_end; q++) {
        if (*q < L'0' || *q > L'9') {
            return 0;
        }
        port = port * 10 + (int)(*q - L'0');
        if (port > 65535) return 0;
    }
    return port == expected_port;
}

static int uri_is_safe_external_https(const wchar_t *uri) {
    if (!uri) return 0;
    return _wcsnicmp(uri, L"https://", 8) == 0;
}

struct HsWebViewHost {
    HWND parent_hwnd;
    wchar_t *user_data_dir;
    wchar_t *initial_url;
    wchar_t *expected_host;
    int expected_port;
    wchar_t *desktop_key;
    HsWebMessageCallback on_msg;
    void *msg_ctx;

    int destroyed;
    int visible;
    RECT pending_bounds;
    int has_bounds;
    int recovery_count;

    ICoreWebView2Environment *env;
    ICoreWebView2Controller *controller;
    ICoreWebView2 *webview;

    EventRegistrationToken tok_web_res;
    EventRegistrationToken tok_nav_start;
    EventRegistrationToken tok_new_win;
    EventRegistrationToken tok_web_msg;
    EventRegistrationToken tok_proc_fail;
};

// Generic COM handler helper structures for pure-C WebView2 callbacks.
typedef struct {
    ICoreWebView2CreateCoreWebView2EnvironmentCompletedHandler iface;
    LONG ref;
    HsWebViewHost *host;
} EnvCompletedHandler;

typedef struct {
    ICoreWebView2CreateCoreWebView2ControllerCompletedHandler iface;
    LONG ref;
    HsWebViewHost *host;
} ControllerCompletedHandler;

typedef struct {
    ICoreWebView2WebResourceRequestedEventHandler iface;
    LONG ref;
    HsWebViewHost *host;
} WebResourceHandler;

typedef struct {
    ICoreWebView2NavigationStartingEventHandler iface;
    LONG ref;
    HsWebViewHost *host;
} NavStartingHandler;

typedef struct {
    ICoreWebView2NewWindowRequestedEventHandler iface;
    LONG ref;
    HsWebViewHost *host;
} NewWindowHandler;

typedef struct {
    ICoreWebView2WebMessageReceivedEventHandler iface;
    LONG ref;
    HsWebViewHost *host;
} WebMessageHandler;

typedef struct {
    ICoreWebView2ProcessFailedEventHandler iface;
    LONG ref;
    HsWebViewHost *host;
} ProcessFailedHandler;

static int start_wv2_env_async(HsWebViewHost *host);

// --- WebResourceRequested Handler (exact-origin X-HS-PRX-Desktop-Key injection) ---
static HRESULT STDMETHODCALLTYPE webres_qi(ICoreWebView2WebResourceRequestedEventHandler *This, REFIID riid, void **ppv) {
    if (IsEqualIID(riid, &IID_IUnknown) || IsEqualIID(riid, &IID_ICoreWebView2WebResourceRequestedEventHandler)) {
        *ppv = This;
        This->lpVtbl->AddRef(This);
        return S_OK;
    }
    *ppv = NULL;
    return E_NOINTERFACE;
}
static ULONG STDMETHODCALLTYPE webres_addref(ICoreWebView2WebResourceRequestedEventHandler *This) {
    WebResourceHandler *self = (WebResourceHandler *)This;
    return (ULONG)InterlockedIncrement(&self->ref);
}
static ULONG STDMETHODCALLTYPE webres_release(ICoreWebView2WebResourceRequestedEventHandler *This) {
    WebResourceHandler *self = (WebResourceHandler *)This;
    ULONG r = (ULONG)InterlockedDecrement(&self->ref);
    if (r == 0) free(self);
    return r;
}
static HRESULT STDMETHODCALLTYPE webres_invoke(
    ICoreWebView2WebResourceRequestedEventHandler *This,
    ICoreWebView2 *sender,
    ICoreWebView2WebResourceRequestedEventArgs *args
) {
    (void)sender;
    WebResourceHandler *self = (WebResourceHandler *)This;
    HsWebViewHost *host = self->host;
    if (!host || host->destroyed || !host->desktop_key || host->desktop_key[0] == L'\0') {
        return S_OK;
    }
    ICoreWebView2WebResourceRequest *req = NULL;
    if (FAILED(ICoreWebView2WebResourceRequestedEventArgs_get_Request(args, &req)) || !req) {
        return S_OK;
    }
    LPWSTR uri = NULL;
    if (SUCCEEDED(ICoreWebView2WebResourceRequest_get_Uri(req, &uri)) && uri) {
        if (uri_matches_trusted_origin(uri, host->expected_host, host->expected_port)) {
            ICoreWebView2HttpRequestHeaders *hdrs = NULL;
            if (SUCCEEDED(ICoreWebView2WebResourceRequest_get_Headers(req, &hdrs)) && hdrs) {
                ICoreWebView2HttpRequestHeaders_SetHeader(hdrs, L"X-HS-PRX-Desktop-Key", host->desktop_key);
                ICoreWebView2HttpRequestHeaders_Release(hdrs);
            }
        }
        CoTaskMemFree(uri);
    }
    ICoreWebView2WebResourceRequest_Release(req);
    return S_OK;
}
static ICoreWebView2WebResourceRequestedEventHandlerVtbl g_webres_vtbl = {
    webres_qi, webres_addref, webres_release, webres_invoke
};

// --- NavigationStarting Handler (strict origin guard; external https:// opens default browser) ---
static HRESULT STDMETHODCALLTYPE nav_qi(ICoreWebView2NavigationStartingEventHandler *This, REFIID riid, void **ppv) {
    if (IsEqualIID(riid, &IID_IUnknown) || IsEqualIID(riid, &IID_ICoreWebView2NavigationStartingEventHandler)) {
        *ppv = This;
        This->lpVtbl->AddRef(This);
        return S_OK;
    }
    *ppv = NULL;
    return E_NOINTERFACE;
}
static ULONG STDMETHODCALLTYPE nav_addref(ICoreWebView2NavigationStartingEventHandler *This) {
    return (ULONG)InterlockedIncrement(&((NavStartingHandler *)This)->ref);
}
static ULONG STDMETHODCALLTYPE nav_release(ICoreWebView2NavigationStartingEventHandler *This) {
    NavStartingHandler *self = (NavStartingHandler *)This;
    ULONG r = (ULONG)InterlockedDecrement(&self->ref);
    if (r == 0) free(self);
    return r;
}
static HRESULT STDMETHODCALLTYPE nav_invoke(
    ICoreWebView2NavigationStartingEventHandler *This,
    ICoreWebView2 *sender,
    ICoreWebView2NavigationStartingEventArgs *args
) {
    (void)sender;
    HsWebViewHost *host = ((NavStartingHandler *)This)->host;
    if (!host || host->destroyed) return S_OK;
    LPWSTR uri = NULL;
    if (SUCCEEDED(ICoreWebView2NavigationStartingEventArgs_get_Uri(args, &uri)) && uri) {
        if (!uri_matches_trusted_origin(uri, host->expected_host, host->expected_port)) {
            ICoreWebView2NavigationStartingEventArgs_put_Cancel(args, TRUE);
            if (uri_is_safe_external_https(uri)) {
                ShellExecuteW(NULL, L"open", uri, NULL, NULL, SW_SHOWNORMAL);
            }
        }
        CoTaskMemFree(uri);
    }
    return S_OK;
}
static ICoreWebView2NavigationStartingEventHandlerVtbl g_nav_vtbl = {
    nav_qi, nav_addref, nav_release, nav_invoke
};

// --- NewWindowRequested Handler ---
static HRESULT STDMETHODCALLTYPE newwin_qi(ICoreWebView2NewWindowRequestedEventHandler *This, REFIID riid, void **ppv) {
    if (IsEqualIID(riid, &IID_IUnknown) || IsEqualIID(riid, &IID_ICoreWebView2NewWindowRequestedEventHandler)) {
        *ppv = This;
        This->lpVtbl->AddRef(This);
        return S_OK;
    }
    *ppv = NULL;
    return E_NOINTERFACE;
}
static ULONG STDMETHODCALLTYPE newwin_addref(ICoreWebView2NewWindowRequestedEventHandler *This) {
    return (ULONG)InterlockedIncrement(&((NewWindowHandler *)This)->ref);
}
static ULONG STDMETHODCALLTYPE newwin_release(ICoreWebView2NewWindowRequestedEventHandler *This) {
    NewWindowHandler *self = (NewWindowHandler *)This;
    ULONG r = (ULONG)InterlockedDecrement(&self->ref);
    if (r == 0) free(self);
    return r;
}
static HRESULT STDMETHODCALLTYPE newwin_invoke(
    ICoreWebView2NewWindowRequestedEventHandler *This,
    ICoreWebView2 *sender,
    ICoreWebView2NewWindowRequestedEventArgs *args
) {
    (void)This; (void)sender;
    LPWSTR uri = NULL;
    ICoreWebView2NewWindowRequestedEventArgs_put_Handled(args, TRUE);
    if (SUCCEEDED(ICoreWebView2NewWindowRequestedEventArgs_get_Uri(args, &uri)) && uri) {
        if (uri_is_safe_external_https(uri)) {
            ShellExecuteW(NULL, L"open", uri, NULL, NULL, SW_SHOWNORMAL);
        }
        CoTaskMemFree(uri);
    }
    return S_OK;
}
static ICoreWebView2NewWindowRequestedEventHandlerVtbl g_newwin_vtbl = {
    newwin_qi, newwin_addref, newwin_release, newwin_invoke
};

// --- WebMessageReceived Handler (verifies exact trusted origin before dispatching to Go) ---
static HRESULT STDMETHODCALLTYPE webmsg_qi(ICoreWebView2WebMessageReceivedEventHandler *This, REFIID riid, void **ppv) {
    if (IsEqualIID(riid, &IID_IUnknown) || IsEqualIID(riid, &IID_ICoreWebView2WebMessageReceivedEventHandler)) {
        *ppv = This;
        This->lpVtbl->AddRef(This);
        return S_OK;
    }
    *ppv = NULL;
    return E_NOINTERFACE;
}
static ULONG STDMETHODCALLTYPE webmsg_addref(ICoreWebView2WebMessageReceivedEventHandler *This) {
    return (ULONG)InterlockedIncrement(&((WebMessageHandler *)This)->ref);
}
static ULONG STDMETHODCALLTYPE webmsg_release(ICoreWebView2WebMessageReceivedEventHandler *This) {
    WebMessageHandler *self = (WebMessageHandler *)This;
    ULONG r = (ULONG)InterlockedDecrement(&self->ref);
    if (r == 0) free(self);
    return r;
}
static HRESULT STDMETHODCALLTYPE webmsg_invoke(
    ICoreWebView2WebMessageReceivedEventHandler *This,
    ICoreWebView2 *sender,
    ICoreWebView2WebMessageReceivedEventArgs *args
) {
    (void)sender;
    HsWebViewHost *host = ((WebMessageHandler *)This)->host;
    if (!host || host->destroyed || !host->on_msg) return S_OK;

    LPWSTR source = NULL;
    int trusted = 0;
    if (SUCCEEDED(ICoreWebView2WebMessageReceivedEventArgs_get_Source(args, &source)) && source) {
        trusted = uri_matches_trusted_origin(source, host->expected_host, host->expected_port);
        CoTaskMemFree(source);
    }
    if (!trusted) {
        return S_OK;
    }
    LPWSTR jsonW = NULL;
    if (SUCCEEDED(ICoreWebView2WebMessageReceivedEventArgs_get_WebMessageAsJson(args, &jsonW)) && jsonW) {
        char *utf8 = wstr_to_utf8(jsonW);
        if (utf8) {
            host->on_msg(utf8, host->msg_ctx);
            free(utf8);
        }
        CoTaskMemFree(jsonW);
    }
    return S_OK;
}
static ICoreWebView2WebMessageReceivedEventHandlerVtbl g_webmsg_vtbl = {
    webmsg_qi, webmsg_addref, webmsg_release, webmsg_invoke
};

// --- ProcessFailed Handler (auto-recovers crashed renderer without affecting proxy engine) ---
static HRESULT STDMETHODCALLTYPE pfail_qi(ICoreWebView2ProcessFailedEventHandler *This, REFIID riid, void **ppv) {
    if (IsEqualIID(riid, &IID_IUnknown) || IsEqualIID(riid, &IID_ICoreWebView2ProcessFailedEventHandler)) {
        *ppv = This;
        This->lpVtbl->AddRef(This);
        return S_OK;
    }
    *ppv = NULL;
    return E_NOINTERFACE;
}
static ULONG STDMETHODCALLTYPE pfail_addref(ICoreWebView2ProcessFailedEventHandler *This) {
    return (ULONG)InterlockedIncrement(&((ProcessFailedHandler *)This)->ref);
}
static ULONG STDMETHODCALLTYPE pfail_release(ICoreWebView2ProcessFailedEventHandler *This) {
    ProcessFailedHandler *self = (ProcessFailedHandler *)This;
    ULONG r = (ULONG)InterlockedDecrement(&self->ref);
    if (r == 0) free(self);
    return r;
}
static HRESULT STDMETHODCALLTYPE pfail_invoke(
    ICoreWebView2ProcessFailedEventHandler *This,
    ICoreWebView2 *sender,
    ICoreWebView2ProcessFailedEventArgs *args
) {
    (void)sender;
    HsWebViewHost *host = ((ProcessFailedHandler *)This)->host;
    if (!host || host->destroyed) return S_OK;

    COREWEBVIEW2_PROCESS_FAILED_KIND kind = COREWEBVIEW2_PROCESS_FAILED_KIND_BROWSER_PROCESS_EXITED;
    ICoreWebView2ProcessFailedEventArgs_get_ProcessFailedKind(args, &kind);
    if (kind == COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_EXITED && host->webview) {
        ICoreWebView2_Reload(host->webview);
    } else if (kind == COREWEBVIEW2_PROCESS_FAILED_KIND_BROWSER_PROCESS_EXITED && host->recovery_count < 3) {
        host->recovery_count++;
        if (host->webview) {
            ICoreWebView2_Release(host->webview);
            host->webview = NULL;
        }
        if (host->controller) {
            ICoreWebView2Controller_Close(host->controller);
            ICoreWebView2Controller_Release(host->controller);
            host->controller = NULL;
        }
        if (host->env) {
            ICoreWebView2Environment_Release(host->env);
            host->env = NULL;
        }
        start_wv2_env_async(host);
    }
    return S_OK;
}
static ICoreWebView2ProcessFailedEventHandlerVtbl g_pfail_vtbl = {
    pfail_qi, pfail_addref, pfail_release, pfail_invoke
};

// --- ControllerCompleted Handler ---
static HRESULT STDMETHODCALLTYPE ctrl_qi(ICoreWebView2CreateCoreWebView2ControllerCompletedHandler *This, REFIID riid, void **ppv) {
    if (IsEqualIID(riid, &IID_IUnknown) || IsEqualIID(riid, &IID_ICoreWebView2CreateCoreWebView2ControllerCompletedHandler)) {
        *ppv = This;
        This->lpVtbl->AddRef(This);
        return S_OK;
    }
    *ppv = NULL;
    return E_NOINTERFACE;
}
static ULONG STDMETHODCALLTYPE ctrl_addref(ICoreWebView2CreateCoreWebView2ControllerCompletedHandler *This) {
    return (ULONG)InterlockedIncrement(&((ControllerCompletedHandler *)This)->ref);
}
static ULONG STDMETHODCALLTYPE ctrl_release(ICoreWebView2CreateCoreWebView2ControllerCompletedHandler *This) {
    ControllerCompletedHandler *self = (ControllerCompletedHandler *)This;
    ULONG r = (ULONG)InterlockedDecrement(&self->ref);
    if (r == 0) free(self);
    return r;
}
static void report_wv2_init_failure(HsWebViewHost *host, const wchar_t *stage, HRESULT hr) {
    if (!host || host->destroyed) return;
    if (host->controller) {
        ICoreWebView2Controller_Close(host->controller);
        ICoreWebView2Controller_Release(host->controller);
        host->controller = NULL;
    }
    if (host->env) {
        ICoreWebView2Environment_Release(host->env);
        host->env = NULL;
    }
    if (host->parent_hwnd && IsWindowVisible(host->parent_hwnd)) {
        wchar_t msg[512];
        _snwprintf(msg, 512,
            L"HS-PRX 桌面内置界面（WebView2）初始化失败（%ls，错误码 0x%08lX）。\n\n"
            L"代理内核仍在后台正常运行。请尝试重启 HS-PRX，或重新安装/修复 Microsoft Edge WebView2 Runtime。",
            stage ? stage : L"init", (unsigned long)hr);
        msg[511] = L'\0';
        MessageBoxW(host->parent_hwnd, msg, L"HS-PRX 界面初始化失败", MB_ICONWARNING | MB_OK);
    }
}

static HRESULT STDMETHODCALLTYPE ctrl_invoke(
    ICoreWebView2CreateCoreWebView2ControllerCompletedHandler *This,
    HRESULT errorCode,
    ICoreWebView2Controller *createdController
) {
    HsWebViewHost *host = ((ControllerCompletedHandler *)This)->host;
    if (!host || host->destroyed) {
        return S_OK;
    }
    if (FAILED(errorCode) || !createdController) {
        report_wv2_init_failure(host, L"CreateController", FAILED(errorCode) ? errorCode : E_POINTER);
        return S_OK;
    }
    ICoreWebView2Controller_AddRef(createdController);
    host->controller = createdController;

    ICoreWebView2 *wv = NULL;
    HRESULT wvHr = ICoreWebView2Controller_get_CoreWebView2(createdController, &wv);
    if (FAILED(wvHr) || !wv) {
        report_wv2_init_failure(host, L"get_CoreWebView2", FAILED(wvHr) ? wvHr : E_POINTER);
        return S_OK;
    }
    host->webview = wv;

    // Harden WebView2 settings for local native desktop shell.
    ICoreWebView2Settings *settings = NULL;
    if (SUCCEEDED(ICoreWebView2_get_Settings(wv, &settings)) && settings) {
        ICoreWebView2Settings_put_IsStatusBarEnabled(settings, FALSE);
        ICoreWebView2Settings_put_AreDefaultContextMenusEnabled(settings, TRUE);
        ICoreWebView2Settings_put_IsZoomControlEnabled(settings, FALSE);
        ICoreWebView2Settings_put_IsWebMessageEnabled(settings, TRUE);
        ICoreWebView2Settings_Release(settings);
    }

    // Intercept loopback http requests to inject exact-origin X-HS-PRX-Desktop-Key header.
    ICoreWebView2_AddWebResourceRequestedFilter(wv, L"http://127.0.0.1:*/*", COREWEBVIEW2_WEB_RESOURCE_CONTEXT_ALL);
    WebResourceHandler *wr = (WebResourceHandler *)calloc(1, sizeof(WebResourceHandler));
    if (wr) {
        wr->iface.lpVtbl = &g_webres_vtbl;
        wr->ref = 1;
        wr->host = host;
        ICoreWebView2_add_WebResourceRequested(wv, &wr->iface, &host->tok_web_res);
        wr->iface.lpVtbl->Release(&wr->iface);
    }

    NavStartingHandler *nh = (NavStartingHandler *)calloc(1, sizeof(NavStartingHandler));
    if (nh) {
        nh->iface.lpVtbl = &g_nav_vtbl;
        nh->ref = 1;
        nh->host = host;
        ICoreWebView2_add_NavigationStarting(wv, &nh->iface, &host->tok_nav_start);
        nh->iface.lpVtbl->Release(&nh->iface);
    }

    NewWindowHandler *nwh = (NewWindowHandler *)calloc(1, sizeof(NewWindowHandler));
    if (nwh) {
        nwh->iface.lpVtbl = &g_newwin_vtbl;
        nwh->ref = 1;
        nwh->host = host;
        ICoreWebView2_add_NewWindowRequested(wv, &nwh->iface, &host->tok_new_win);
        nwh->iface.lpVtbl->Release(&nwh->iface);
    }

    WebMessageHandler *wmh = (WebMessageHandler *)calloc(1, sizeof(WebMessageHandler));
    if (wmh) {
        wmh->iface.lpVtbl = &g_webmsg_vtbl;
        wmh->ref = 1;
        wmh->host = host;
        ICoreWebView2_add_WebMessageReceived(wv, &wmh->iface, &host->tok_web_msg);
        wmh->iface.lpVtbl->Release(&wmh->iface);
    }

    ProcessFailedHandler *pfh = (ProcessFailedHandler *)calloc(1, sizeof(ProcessFailedHandler));
    if (pfh) {
        pfh->iface.lpVtbl = &g_pfail_vtbl;
        pfh->ref = 1;
        pfh->host = host;
        ICoreWebView2_add_ProcessFailed(wv, &pfh->iface, &host->tok_proc_fail);
        pfh->iface.lpVtbl->Release(&pfh->iface);
    }

    RECT rc;
    if (host->has_bounds) {
        rc = host->pending_bounds;
    } else {
        GetClientRect(host->parent_hwnd, &rc);
    }
    ICoreWebView2Controller_put_Bounds(createdController, rc);
    ICoreWebView2Controller_put_IsVisible(createdController, host->visible ? TRUE : FALSE);

    if (host->initial_url && host->initial_url[0] != L'\0') {
        ICoreWebView2_Navigate(wv, host->initial_url);
    }
    return S_OK;
}
static ICoreWebView2CreateCoreWebView2ControllerCompletedHandlerVtbl g_ctrl_vtbl = {
    ctrl_qi, ctrl_addref, ctrl_release, ctrl_invoke
};

// --- EnvironmentCompleted Handler ---
static HRESULT STDMETHODCALLTYPE env_qi(ICoreWebView2CreateCoreWebView2EnvironmentCompletedHandler *This, REFIID riid, void **ppv) {
    if (IsEqualIID(riid, &IID_IUnknown) || IsEqualIID(riid, &IID_ICoreWebView2CreateCoreWebView2EnvironmentCompletedHandler)) {
        *ppv = This;
        This->lpVtbl->AddRef(This);
        return S_OK;
    }
    *ppv = NULL;
    return E_NOINTERFACE;
}
static ULONG STDMETHODCALLTYPE env_addref(ICoreWebView2CreateCoreWebView2EnvironmentCompletedHandler *This) {
    return (ULONG)InterlockedIncrement(&((EnvCompletedHandler *)This)->ref);
}
static ULONG STDMETHODCALLTYPE env_release(ICoreWebView2CreateCoreWebView2EnvironmentCompletedHandler *This) {
    EnvCompletedHandler *self = (EnvCompletedHandler *)This;
    ULONG r = (ULONG)InterlockedDecrement(&self->ref);
    if (r == 0) free(self);
    return r;
}
static HRESULT STDMETHODCALLTYPE env_invoke(
    ICoreWebView2CreateCoreWebView2EnvironmentCompletedHandler *This,
    HRESULT errorCode,
    ICoreWebView2Environment *createdEnvironment
) {
    HsWebViewHost *host = ((EnvCompletedHandler *)This)->host;
    if (!host || host->destroyed) {
        return S_OK;
    }
    if (FAILED(errorCode) || !createdEnvironment) {
        report_wv2_init_failure(host, L"CreateEnvironment", FAILED(errorCode) ? errorCode : E_POINTER);
        return S_OK;
    }
    ICoreWebView2Environment_AddRef(createdEnvironment);
    host->env = createdEnvironment;

    ControllerCompletedHandler *ch = (ControllerCompletedHandler *)calloc(1, sizeof(ControllerCompletedHandler));
    if (!ch) {
        report_wv2_init_failure(host, L"AllocControllerHandler", E_OUTOFMEMORY);
        return E_OUTOFMEMORY;
    }
    ch->iface.lpVtbl = &g_ctrl_vtbl;
    ch->ref = 1;
    ch->host = host;
    HRESULT cHr = ICoreWebView2Environment_CreateCoreWebView2Controller(createdEnvironment, host->parent_hwnd, &ch->iface);
    ch->iface.lpVtbl->Release(&ch->iface);
    if (FAILED(cHr)) {
        report_wv2_init_failure(host, L"StartCreateController", cHr);
    }
    return S_OK;
}
static ICoreWebView2CreateCoreWebView2EnvironmentCompletedHandlerVtbl g_env_vtbl = {
    env_qi, env_addref, env_release, env_invoke
};

static int start_wv2_env_async(HsWebViewHost *host) {
    if (!ensure_wv2_loader()) {
        return 0;
    }
    EnvCompletedHandler *eh = (EnvCompletedHandler *)calloc(1, sizeof(EnvCompletedHandler));
    if (!eh) return 0;
    eh->iface.lpVtbl = &g_env_vtbl;
    eh->ref = 1;
    eh->host = host;
    HRESULT hr = g_fn_create_env(NULL, host->user_data_dir, NULL, &eh->iface);
    eh->iface.lpVtbl->Release(&eh->iface);
    return SUCCEEDED(hr) ? 1 : 0;
}

int hs_wv2_create(
    HWND parent_hwnd,
    const wchar_t *user_data_dir,
    const wchar_t *initial_url,
    const wchar_t *expected_host,
    int expected_port,
    const wchar_t *desktop_key,
    HsWebMessageCallback on_msg,
    void *msg_ctx,
    HsWebViewHost **out_host
) {
    if (!out_host || !parent_hwnd) return 0;
    *out_host = NULL;
    if (!ensure_wv2_loader()) {
        return 0;
    }
    HsWebViewHost *host = (HsWebViewHost *)calloc(1, sizeof(HsWebViewHost));
    if (!host) return 0;
    host->parent_hwnd = parent_hwnd;
    host->user_data_dir = dup_wstr(user_data_dir);
    host->initial_url = dup_wstr(initial_url);
    host->expected_host = dup_wstr(expected_host);
    host->expected_port = expected_port;
    host->desktop_key = dup_wstr(desktop_key);
    host->on_msg = on_msg;
    host->msg_ctx = msg_ctx;
    host->visible = IsWindowVisible(parent_hwnd) ? 1 : 0;

    if (!start_wv2_env_async(host)) {
        hs_wv2_destroy(host);
        return 0;
    }
    *out_host = host;
    return 1;
}

void hs_wv2_update_auth(HsWebViewHost *host, const wchar_t *expected_host, int expected_port, const wchar_t *desktop_key) {
    if (!host || host->destroyed) return;
    free(host->expected_host);
    free(host->desktop_key);
    host->expected_host = dup_wstr(expected_host);
    host->expected_port = expected_port;
    host->desktop_key = dup_wstr(desktop_key);
}

void hs_wv2_resize(HsWebViewHost *host, RECT bounds) {
    if (!host || host->destroyed) return;
    host->pending_bounds = bounds;
    host->has_bounds = 1;
    if (host->controller) {
        ICoreWebView2Controller_put_Bounds(host->controller, bounds);
    }
}

void hs_wv2_set_visible(HsWebViewHost *host, int visible) {
    if (!host || host->destroyed) return;
    host->visible = visible ? 1 : 0;
    if (host->controller) {
        ICoreWebView2Controller_put_IsVisible(host->controller, host->visible ? TRUE : FALSE);
    }
}

void hs_wv2_navigate(HsWebViewHost *host, const wchar_t *url) {
    if (!host || host->destroyed || !url) return;
    free(host->initial_url);
    host->initial_url = dup_wstr(url);
    if (host->webview) {
        ICoreWebView2_Navigate(host->webview, url);
    }
}

void hs_wv2_exec_js(HsWebViewHost *host, const wchar_t *script) {
    if (!host || host->destroyed || !host->webview || !script) return;
    ICoreWebView2_ExecuteScript(host->webview, script, NULL);
}

void hs_wv2_destroy(HsWebViewHost *host) {
    if (!host) return;
    host->destroyed = 1;
    if (host->webview) {
        ICoreWebView2_Release(host->webview);
        host->webview = NULL;
    }
    if (host->controller) {
        ICoreWebView2Controller_Close(host->controller);
        ICoreWebView2Controller_Release(host->controller);
        host->controller = NULL;
    }
    if (host->env) {
        ICoreWebView2Environment_Release(host->env);
        host->env = NULL;
    }
    free(host->user_data_dir);
    free(host->initial_url);
    free(host->expected_host);
    free(host->desktop_key);
    free(host);
}

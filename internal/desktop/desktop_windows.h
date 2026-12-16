//go:build windows && desktop && cgo

#ifndef HS_PRX_DESKTOP_WINDOWS_H
#define HS_PRX_DESKTOP_WINDOWS_H

#define WIN32_LEAN_AND_MEAN
#include <windows.h>

// Shared WebView2 host handle (supports both main window and V2 taskbar popover window).
typedef struct HsWebViewHost HsWebViewHost;

// Callback invoked when WebView2 receives a verified same-origin JSON message from JS.
typedef void (*HsWebMessageCallback)(const char *utf8_json, void *ctx);

// WebView2 lifecycle & security API (webview_windows.c).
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
);
void hs_wv2_update_auth(HsWebViewHost *host, const wchar_t *expected_host, int expected_port, const wchar_t *desktop_key);
void hs_wv2_resize(HsWebViewHost *host, RECT bounds);
void hs_wv2_set_visible(HsWebViewHost *host, int visible);
void hs_wv2_navigate(HsWebViewHost *host, const wchar_t *url);
void hs_wv2_exec_js(HsWebViewHost *host, const wchar_t *script);
void hs_wv2_destroy(HsWebViewHost *host);
int  hs_wv2_is_runtime_available(void);
void hs_wv2_show_missing_runtime_dialog(HWND owner);

// Main Windows desktop entrypoint and Go-callable controls (desktop_windows.c).
int  hs_prx_win_run(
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
);
void hs_prx_win_update_auth(const char *expected_host, int expected_port, const char *desktop_key, const char *fresh_url, const char *fresh_popover_url);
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
);
void hs_prx_win_show_critical(const char *title, const char *message);
int  hs_prx_win_send_balloon(const char *title, const char *message, int urgent);
void hs_prx_win_set_theme(const char *theme);
void hs_prx_win_copy_text(const char *utf8_text);
void hs_prx_win_save_file(const char *req_id, const char *suggested_name, const char *utf8_content);
void hs_prx_win_open_external(const char *url);
void hs_prx_win_activate(void);
void hs_prx_win_show_main_tab(const char *tab, const char *anchor);
void hs_prx_win_resize_popover(int height_css);
void hs_prx_win_reload_main(const char *tab, const char *anchor);
void hs_prx_win_hide_popover(void);
void hs_prx_win_quit(void);

#endif

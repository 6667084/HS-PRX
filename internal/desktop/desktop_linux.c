//go:build linux && desktop

#include <gtk/gtk.h>
#include <webkit2/webkit2.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

extern void hsPrxLinuxToggleCore(int wantRunning);
extern void hsPrxLinuxSetRoutingMode(char *mode);
extern void hsPrxLinuxProbeNow(void);
extern void hsPrxLinuxOnQuit(void);

static GtkWidget *g_window = NULL;
static GtkWidget *g_web_view = NULL;
static char *g_initial_url = NULL;
static char *g_update_latest = NULL;
static char *g_route_mode = NULL;
static gboolean g_core_running = FALSE;
G_GNUC_BEGIN_IGNORE_DEPRECATIONS
static GtkStatusIcon *g_tray = NULL;
G_GNUC_END_IGNORE_DEPRECATIONS
static gboolean g_quitting = FALSE;
static gboolean g_dialog_open = FALSE;
static GtkWidget *g_active_dialog = NULL;
static gboolean g_hide_tray = FALSE;
static gboolean g_hide_taskbar = FALSE;

static void show_window(GtkWidget *w, gpointer data) {
    (void)w; (void)data;
    if (g_window) {
        gtk_widget_show_all(g_window);
        gtk_window_present(GTK_WINDOW(g_window));
    }
}

static void toggle_window(GtkWidget *w, gpointer data) {
    (void)w; (void)data;
    if (!g_window) return;
    if (gtk_widget_get_visible(g_window)) {
        gtk_widget_hide(g_window);
    } else {
        show_window(NULL, NULL);
    }
}

static void open_app_update(GtkWidget *w, gpointer data) {
    (void)w; (void)data;
    show_window(NULL, NULL);
G_GNUC_BEGIN_IGNORE_DEPRECATIONS
    if (g_web_view) {
        webkit_web_view_run_javascript(
            WEBKIT_WEB_VIEW(g_web_view),
            "if (window.hsprxNavigateTab) window.hsprxNavigateTab('system', 'app-update');",
            NULL, NULL, NULL
        );
    }
G_GNUC_END_IGNORE_DEPRECATIONS
}

static void on_toggle_core(GtkWidget *w, gpointer data) {
    (void)w;
    hsPrxLinuxToggleCore(GPOINTER_TO_INT(data));
}

static void on_route_mode(GtkWidget *w, gpointer data) {
    (void)w;
    if (data) {
        hsPrxLinuxSetRoutingMode((char *)data);
    }
}

static void on_probe(GtkWidget *w, gpointer data) {
    (void)w; (void)data;
    hsPrxLinuxProbeNow();
}

static void on_quit(GtkWidget *w, gpointer data) {
    (void)w; (void)data;
    if (g_quitting) return;
    g_quitting = TRUE;
    // gtk_dialog_run() spins its own nested loop that gtk_main_quit() does not end; close an
    // open alert first so quitting (signal, self-upgrade, tray menu) never waits for a click.
    if (g_active_dialog) {
        gtk_dialog_response(GTK_DIALOG(g_active_dialog), GTK_RESPONSE_DELETE_EVENT);
    }
    hsPrxLinuxOnQuit();
    gtk_main_quit();
}

static void on_window_destroy(GtkWidget *w, gpointer data) {
    (void)w; (void)data;
    // The window (and the web view inside it) is gone; later idle callbacks must not touch it.
    g_window = NULL;
    g_web_view = NULL;
}

static gboolean on_delete_event(GtkWidget *widget, GdkEvent *event, gpointer data) {
    (void)event; (void)data;
    if (g_quitting) {
        return FALSE;
    }
G_GNUC_BEGIN_IGNORE_DEPRECATIONS
    // Only hide to tray if the tray icon is visible and embedded.
    if (!g_hide_tray && g_tray && gtk_status_icon_is_embedded(g_tray)) {
        gtk_widget_hide(widget);
        return TRUE;
    }
G_GNUC_END_IGNORE_DEPRECATIONS
    on_quit(widget, NULL);
    return FALSE;
}

static void destroy_popup_menu(GtkMenuShell *menu, gpointer data) {
    (void)data;
    gtk_widget_destroy(GTK_WIDGET(menu));
}

G_GNUC_BEGIN_IGNORE_DEPRECATIONS
static void on_tray_activate(GtkStatusIcon *icon, gpointer data) {
    (void)icon; (void)data;
    toggle_window(NULL, NULL);
}

static void on_tray_popup(GtkStatusIcon *icon, guint button, guint activate_time, gpointer data) {
    (void)data;
    GtkWidget *menu = gtk_menu_new();
    const char *toggle_lbl = (g_window && gtk_widget_get_visible(g_window)) ? "隐藏主界面" : "展开主界面";
    GtkWidget *openItem = gtk_menu_item_new_with_label(toggle_lbl);
    gboolean want_run = !g_core_running;
    GtkWidget *coreItem = gtk_menu_item_new_with_label(want_run ? "启动代理内核" : "停止代理内核");
    GtkWidget *probeItem = gtk_menu_item_new_with_label("立即检测节点（真实延迟 + TCP）");
    GtkWidget *routeRoot = gtk_menu_item_new_with_label("分流模式");
    GtkWidget *routeSub = gtk_menu_new();
    const char *mode_keys[3] = {"bypass_cn", "whitelist", "blacklist"};
    const char *mode_labels[3] = {"绕过中国大陆", "白名单模式", "黑名单模式"};
    for (int i = 0; i < 3; i++) {
        gboolean active = (g_route_mode && strcmp(g_route_mode, mode_keys[i]) == 0);
        char lbl[64];
        snprintf(lbl, sizeof(lbl), "%s%s", active ? "✓ " : "   ", mode_labels[i]);
        GtkWidget *mi = gtk_menu_item_new_with_label(lbl);
        g_signal_connect(mi, "activate", G_CALLBACK(on_route_mode), (gpointer)mode_keys[i]);
        gtk_menu_shell_append(GTK_MENU_SHELL(routeSub), mi);
    }
    gtk_menu_item_set_submenu(GTK_MENU_ITEM(routeRoot), routeSub);
    GtkWidget *quitItem = gtk_menu_item_new_with_label("退出 HS-PRX");

    g_signal_connect(openItem, "activate", G_CALLBACK(toggle_window), NULL);
    g_signal_connect(coreItem, "activate", G_CALLBACK(on_toggle_core), GINT_TO_POINTER(want_run ? 1 : 0));
    g_signal_connect(probeItem, "activate", G_CALLBACK(on_probe), NULL);
    g_signal_connect(quitItem, "activate", G_CALLBACK(on_quit), NULL);
    g_signal_connect(menu, "selection-done", G_CALLBACK(destroy_popup_menu), NULL);

    gtk_menu_shell_append(GTK_MENU_SHELL(menu), openItem);
    if (g_update_latest && g_update_latest[0] != '\0') {
        char upd_label[128];
        snprintf(upd_label, sizeof(upd_label), "发现新版 v%s · 前往更新…", g_update_latest);
        GtkWidget *updItem = gtk_menu_item_new_with_label(upd_label);
        g_signal_connect(updItem, "activate", G_CALLBACK(open_app_update), NULL);
        gtk_menu_shell_append(GTK_MENU_SHELL(menu), updItem);
    }
    gtk_menu_shell_append(GTK_MENU_SHELL(menu), gtk_separator_menu_item_new());
    gtk_menu_shell_append(GTK_MENU_SHELL(menu), coreItem);
    gtk_menu_shell_append(GTK_MENU_SHELL(menu), probeItem);
    gtk_menu_shell_append(GTK_MENU_SHELL(menu), routeRoot);
    gtk_menu_shell_append(GTK_MENU_SHELL(menu), gtk_separator_menu_item_new());
    gtk_menu_shell_append(GTK_MENU_SHELL(menu), quitItem);
    gtk_widget_show_all(menu);

    gtk_menu_popup(GTK_MENU(menu), NULL, NULL, gtk_status_icon_position_menu, icon, button, activate_time);
}
G_GNUC_END_IGNORE_DEPRECATIONS

typedef struct {
    char *title;
    char *message;
} CriticalArgs;

typedef struct {
    char *tooltip;
    char *route_mode;
    int core_running;
    char *app_update_latest;
    int hide_taskbar;
    int hide_tray;
} TrayUpdateArgs;

static void free_critical_args(gpointer user_data) {
    CriticalArgs *args = (CriticalArgs *)user_data;
    if (!args) return;
    free(args->title);
    free(args->message);
    free(args);
}

static void free_tray_args(gpointer user_data) {
    TrayUpdateArgs *args = (TrayUpdateArgs *)user_data;
    if (!args) return;
    free(args->tooltip);
    free(args->route_mode);
    free(args->app_update_latest);
    free(args);
}

static gboolean idle_show_critical(gpointer user_data) {
    CriticalArgs *args = (CriticalArgs *)user_data;
    if (g_dialog_open || g_quitting) {
        return G_SOURCE_REMOVE;
    }
    g_dialog_open = TRUE;
    GtkWidget *dialog = gtk_message_dialog_new(
        g_window ? GTK_WINDOW(g_window) : NULL,
        GTK_DIALOG_DESTROY_WITH_PARENT,
        GTK_MESSAGE_ERROR,
        GTK_BUTTONS_OK,
        "%s",
        args->title ? args->title : "HS-PRX 严重告警"
    );
    if (args->message && args->message[0] != '\0') {
        gtk_message_dialog_format_secondary_text(GTK_MESSAGE_DIALOG(dialog), "%s", args->message);
    }
    gtk_window_set_keep_above(GTK_WINDOW(dialog), TRUE);
    g_active_dialog = dialog;
    gtk_dialog_run(GTK_DIALOG(dialog));
    g_active_dialog = NULL;
    gtk_widget_destroy(dialog);
    g_dialog_open = FALSE;
    return G_SOURCE_REMOVE;
}

static gboolean idle_update_tray(gpointer user_data) {
    TrayUpdateArgs *args = (TrayUpdateArgs *)user_data;
    if (!args || g_quitting) return G_SOURCE_REMOVE;

    g_hide_tray = (args->hide_tray != 0);
    g_hide_taskbar = (args->hide_taskbar != 0 && !g_hide_tray);
    g_core_running = (args->core_running != 0);
    if (g_route_mode) {
        free(g_route_mode);
        g_route_mode = NULL;
    }
    if (args->route_mode && args->route_mode[0] != '\0') {
        g_route_mode = strdup(args->route_mode);
    }
    if (g_update_latest) {
        free(g_update_latest);
        g_update_latest = NULL;
    }
    if (args->app_update_latest && args->app_update_latest[0] != '\0') {
        g_update_latest = strdup(args->app_update_latest);
    }

    if (g_window) {
        gtk_window_set_skip_taskbar_hint(GTK_WINDOW(g_window), g_hide_taskbar);
        if (g_hide_tray && !gtk_widget_get_visible(g_window)) {
            show_window(NULL, NULL);
        }
    }
G_GNUC_BEGIN_IGNORE_DEPRECATIONS
    if (g_tray) {
        if (args->tooltip) {
            gtk_status_icon_set_tooltip_text(g_tray, args->tooltip);
        }
        gtk_status_icon_set_visible(g_tray, !g_hide_tray);
    }
G_GNUC_END_IGNORE_DEPRECATIONS
    return G_SOURCE_REMOVE;
}

static gboolean idle_quit(gpointer user_data) {
    (void)user_data;
    on_quit(NULL, NULL);
    return G_SOURCE_REMOVE;
}

static gboolean idle_activate(gpointer user_data) {
    (void)user_data;
    if (!g_quitting) show_window(NULL, NULL);
    return G_SOURCE_REMOVE;
}

// Started minimized (login autostart) but no tray icon got embedded — e.g. GNOME / Wayland
// without an AppIndicator extension: show the window, otherwise the app would be unreachable.
static gboolean check_tray_after_start(gpointer user_data) {
    (void)user_data;
    if (g_quitting || !g_window) return G_SOURCE_REMOVE;
G_GNUC_BEGIN_IGNORE_DEPRECATIONS
    gboolean embedded = g_tray && gtk_status_icon_is_embedded(g_tray);
G_GNUC_END_IGNORE_DEPRECATIONS
    if (!embedded && !gtk_widget_get_visible(g_window)) {
        show_window(NULL, NULL);
    }
    return G_SOURCE_REMOVE;
}

static void on_web_process_terminated(WebKitWebView *web_view, WebKitWebProcessTerminationReason reason, gpointer data) {
    (void)reason; (void)data;
    if (g_quitting || !web_view || !g_initial_url) return;
    webkit_web_view_load_uri(web_view, g_initial_url);
}

static gboolean on_decide_policy(WebKitWebView *web_view, WebKitPolicyDecision *decision, WebKitPolicyDecisionType type, gpointer data) {
    (void)web_view; (void)data;
    if (type == WEBKIT_POLICY_DECISION_TYPE_NAVIGATION_ACTION) {
        WebKitNavigationPolicyDecision *nav = WEBKIT_NAVIGATION_POLICY_DECISION(decision);
        WebKitNavigationAction *action = webkit_navigation_policy_decision_get_navigation_action(nav);
        WebKitURIRequest *req = webkit_navigation_action_get_request(action);
        const char *uri = webkit_uri_request_get_uri(req);
        if (uri && (strncmp(uri, "http://127.0.0.1:", 17) == 0 || strncmp(uri, "http://localhost:", 17) == 0 || strncmp(uri, "http://[::1]:", 13) == 0)) {
            webkit_policy_decision_use(decision);
        } else {
            webkit_policy_decision_ignore(decision);
        }
        return TRUE;
    }
    return FALSE;
}

int hs_prx_linux_run(const char *url, const char *title, int minimized, int hide_taskbar, int hide_tray) {
    int argc = 0;
    char **argv = NULL;
    if (!gtk_init_check(&argc, &argv)) {
        return 1;
    }

    g_hide_tray = (hide_tray != 0);
    g_hide_taskbar = (hide_taskbar != 0 && !g_hide_tray);

    g_window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
    gtk_window_set_title(GTK_WINDOW(g_window), title ? title : "HS-PRX");
    gtk_window_set_default_size(GTK_WINDOW(g_window), 1020, 700);
    gtk_window_set_skip_taskbar_hint(GTK_WINDOW(g_window), g_hide_taskbar);
    GtkIconTheme *theme = gtk_icon_theme_get_default();
    const char *icon_name = (theme && gtk_icon_theme_has_icon(theme, "hs-prx"))
        ? "hs-prx"
        : "network-transmit-receive";
    gtk_window_set_icon_name(GTK_WINDOW(g_window), icon_name);
    g_signal_connect(g_window, "delete-event", G_CALLBACK(on_delete_event), NULL);
    g_signal_connect(g_window, "destroy", G_CALLBACK(on_window_destroy), NULL);

    GtkWidget *web = webkit_web_view_new();
    g_web_view = web;
    if (g_initial_url) {
        free(g_initial_url);
        g_initial_url = NULL;
    }
    if (url) {
        g_initial_url = strdup(url);
    }
    g_signal_connect(web, "decide-policy", G_CALLBACK(on_decide_policy), NULL);
    g_signal_connect(web, "web-process-terminated", G_CALLBACK(on_web_process_terminated), NULL);
    gtk_container_add(GTK_CONTAINER(g_window), web);
    if (url) {
        webkit_web_view_load_uri(WEBKIT_WEB_VIEW(web), url);
    }

G_GNUC_BEGIN_IGNORE_DEPRECATIONS
    g_tray = gtk_status_icon_new_from_icon_name(icon_name);
    gtk_status_icon_set_tooltip_text(g_tray, "HS-PRX");
    gtk_status_icon_set_visible(g_tray, !g_hide_tray);
    g_signal_connect(g_tray, "activate", G_CALLBACK(on_tray_activate), NULL);
    g_signal_connect(g_tray, "popup-menu", G_CALLBACK(on_tray_popup), NULL);
G_GNUC_END_IGNORE_DEPRECATIONS

    if (!minimized || g_hide_tray) {
        gtk_widget_show_all(g_window);
    } else {
        g_timeout_add_seconds(5, check_tray_after_start, NULL);
    }
    gtk_main();
    return 0;
}

void hs_prx_linux_update_tray(const char *tooltip, const char *route_mode, int core_running, const char *app_update_latest, int hide_taskbar, int hide_tray) {
    TrayUpdateArgs *args = (TrayUpdateArgs *)malloc(sizeof(TrayUpdateArgs));
    if (!args) return;
    args->tooltip = tooltip ? strdup(tooltip) : NULL;
    args->route_mode = route_mode ? strdup(route_mode) : NULL;
    args->core_running = core_running;
    args->app_update_latest = app_update_latest ? strdup(app_update_latest) : NULL;
    args->hide_taskbar = hide_taskbar;
    args->hide_tray = hide_tray;
    g_idle_add_full(G_PRIORITY_DEFAULT_IDLE, idle_update_tray, args, free_tray_args);
}

void hs_prx_linux_show_critical(const char *title, const char *message) {
    CriticalArgs *args = (CriticalArgs *)malloc(sizeof(CriticalArgs));
    if (!args) return;
    args->title = title ? strdup(title) : NULL;
    args->message = message ? strdup(message) : NULL;
    g_idle_add_full(G_PRIORITY_DEFAULT_IDLE, idle_show_critical, args, free_critical_args);
}

void hs_prx_linux_quit(void) {
    g_idle_add(idle_quit, NULL);
}

// Called (from any thread) when a second launch asks this running instance to come forward.
void hs_prx_linux_activate(void) {
    g_idle_add(idle_activate, NULL);
}

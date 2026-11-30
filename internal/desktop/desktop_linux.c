//go:build linux && desktop

#include <gtk/gtk.h>
#include <webkit2/webkit2.h>
#include <stdlib.h>
#include <string.h>

extern void hsPrxLinuxProbeNow(void);
extern void hsPrxLinuxOnQuit(void);

static GtkWidget *g_window = NULL;
G_GNUC_BEGIN_IGNORE_DEPRECATIONS
static GtkStatusIcon *g_tray = NULL;
G_GNUC_END_IGNORE_DEPRECATIONS
static gboolean g_quitting = FALSE;
static gboolean g_dialog_open = FALSE;

static void show_window(GtkWidget *w, gpointer data) {
    (void)w; (void)data;
    if (g_window) {
        gtk_widget_show_all(g_window);
        gtk_window_present(GTK_WINDOW(g_window));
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
    hsPrxLinuxOnQuit();
    gtk_main_quit();
}

static gboolean on_delete_event(GtkWidget *widget, GdkEvent *event, gpointer data) {
    (void)event; (void)data;
    if (g_quitting) {
        return FALSE;
    }
G_GNUC_BEGIN_IGNORE_DEPRECATIONS
    // Only hide to tray if the tray icon is actually embedded (avoids unreachable hidden window on Wayland/GNOME).
    if (g_tray && gtk_status_icon_is_embedded(g_tray)) {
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
    show_window(NULL, NULL);
}

static void on_tray_popup(GtkStatusIcon *icon, guint button, guint activate_time, gpointer data) {
    (void)data;
    GtkWidget *menu = gtk_menu_new();
    GtkWidget *openItem = gtk_menu_item_new_with_label("Open HS-PRX");
    GtkWidget *probeItem = gtk_menu_item_new_with_label("Probe Nodes");
    GtkWidget *quitItem = gtk_menu_item_new_with_label("Quit");

    g_signal_connect(openItem, "activate", G_CALLBACK(show_window), NULL);
    g_signal_connect(probeItem, "activate", G_CALLBACK(on_probe), NULL);
    g_signal_connect(quitItem, "activate", G_CALLBACK(on_quit), NULL);
    g_signal_connect(menu, "selection-done", G_CALLBACK(destroy_popup_menu), NULL);

    gtk_menu_shell_append(GTK_MENU_SHELL(menu), openItem);
    gtk_menu_shell_append(GTK_MENU_SHELL(menu), probeItem);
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

static void free_critical_args(gpointer user_data) {
    CriticalArgs *args = (CriticalArgs *)user_data;
    if (!args) return;
    free(args->title);
    free(args->message);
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
        args->title ? args->title : "HS-PRX Alert"
    );
    if (args->message && args->message[0] != '\0') {
        gtk_message_dialog_format_secondary_text(GTK_MESSAGE_DIALOG(dialog), "%s", args->message);
    }
    gtk_window_set_keep_above(GTK_WINDOW(dialog), TRUE);
    gtk_dialog_run(GTK_DIALOG(dialog));
    gtk_widget_destroy(dialog);
    g_dialog_open = FALSE;
    return G_SOURCE_REMOVE;
}

static gboolean idle_update_tray(gpointer user_data) {
    char *tip = (char *)user_data;
G_GNUC_BEGIN_IGNORE_DEPRECATIONS
    if (g_tray && tip) {
        gtk_status_icon_set_tooltip_text(g_tray, tip);
    }
G_GNUC_END_IGNORE_DEPRECATIONS
    return G_SOURCE_REMOVE;
}

static gboolean idle_quit(gpointer user_data) {
    (void)user_data;
    on_quit(NULL, NULL);
    return G_SOURCE_REMOVE;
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

int hs_prx_linux_run(const char *url, const char *title, int minimized) {
    int argc = 0;
    char **argv = NULL;
    if (!gtk_init_check(&argc, &argv)) {
        return 1;
    }

    g_window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
    gtk_window_set_title(GTK_WINDOW(g_window), title ? title : "HS-PRX");
    gtk_window_set_default_size(GTK_WINDOW(g_window), 1040, 700);
    GtkIconTheme *theme = gtk_icon_theme_get_default();
    const char *icon_name = (theme && gtk_icon_theme_has_icon(theme, "hs-prx"))
        ? "hs-prx"
        : "network-transmit-receive";
    gtk_window_set_icon_name(GTK_WINDOW(g_window), icon_name);
    g_signal_connect(g_window, "delete-event", G_CALLBACK(on_delete_event), NULL);

    GtkWidget *web = webkit_web_view_new();
    g_signal_connect(web, "decide-policy", G_CALLBACK(on_decide_policy), NULL);
    gtk_container_add(GTK_CONTAINER(g_window), web);
    if (url) {
        webkit_web_view_load_uri(WEBKIT_WEB_VIEW(web), url);
    }

G_GNUC_BEGIN_IGNORE_DEPRECATIONS
    g_tray = gtk_status_icon_new_from_icon_name(icon_name);
    gtk_status_icon_set_tooltip_text(g_tray, "HS-PRX");
    gtk_status_icon_set_visible(g_tray, TRUE);
    g_signal_connect(g_tray, "activate", G_CALLBACK(on_tray_activate), NULL);
    g_signal_connect(g_tray, "popup-menu", G_CALLBACK(on_tray_popup), NULL);
G_GNUC_END_IGNORE_DEPRECATIONS

    if (!minimized) {
        gtk_widget_show_all(g_window);
    }
    gtk_main();
    return 0;
}

void hs_prx_linux_update_tray(const char *tooltip) {
    if (!tooltip) return;
    g_idle_add_full(G_PRIORITY_DEFAULT_IDLE, idle_update_tray, strdup(tooltip), free);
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

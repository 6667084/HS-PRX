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
    g_quitting = TRUE;
    hsPrxLinuxOnQuit();
    gtk_main_quit();
}

static gboolean on_delete_event(GtkWidget *widget, GdkEvent *event, gpointer data) {
    (void)event; (void)data;
    if (g_quitting) {
        return FALSE;
    }
    gtk_widget_hide(widget);
    return TRUE;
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

static gboolean idle_show_critical(gpointer user_data) {
    CriticalArgs *args = (CriticalArgs *)user_data;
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
    free(args->title);
    free(args->message);
    free(args);
    return G_SOURCE_REMOVE;
}

static gboolean idle_update_tray(gpointer user_data) {
    char *tip = (char *)user_data;
G_GNUC_BEGIN_IGNORE_DEPRECATIONS
    if (g_tray && tip) {
        gtk_status_icon_set_tooltip_text(g_tray, tip);
    }
G_GNUC_END_IGNORE_DEPRECATIONS
    free(tip);
    return G_SOURCE_REMOVE;
}

static gboolean idle_quit(gpointer user_data) {
    (void)user_data;
    on_quit(NULL, NULL);
    return G_SOURCE_REMOVE;
}

int hs_prx_linux_run(const char *url, const char *title) {
    int argc = 0;
    char **argv = NULL;
    if (!gtk_init_check(&argc, &argv)) {
        return 1;
    }

    g_window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
    gtk_window_set_title(GTK_WINDOW(g_window), title ? title : "HS-PRX");
    gtk_window_set_default_size(GTK_WINDOW(g_window), 1020, 680);
    g_signal_connect(g_window, "delete-event", G_CALLBACK(on_delete_event), NULL);

    GtkWidget *web = webkit_web_view_new();
    gtk_container_add(GTK_CONTAINER(g_window), web);
    if (url) {
        webkit_web_view_load_uri(WEBKIT_WEB_VIEW(web), url);
    }

G_GNUC_BEGIN_IGNORE_DEPRECATIONS
    g_tray = gtk_status_icon_new_from_icon_name("network-transmit-receive");
    gtk_status_icon_set_tooltip_text(g_tray, "HS-PRX");
    gtk_status_icon_set_visible(g_tray, TRUE);
    g_signal_connect(g_tray, "activate", G_CALLBACK(on_tray_activate), NULL);
    g_signal_connect(g_tray, "popup-menu", G_CALLBACK(on_tray_popup), NULL);
G_GNUC_END_IGNORE_DEPRECATIONS

    gtk_widget_show_all(g_window);
    gtk_main();
    return 0;
}

void hs_prx_linux_update_tray(const char *tooltip) {
    if (!tooltip) return;
    g_idle_add(idle_update_tray, strdup(tooltip));
}

void hs_prx_linux_show_critical(const char *title, const char *message) {
    CriticalArgs *args = (CriticalArgs *)malloc(sizeof(CriticalArgs));
    if (!args) return;
    args->title = title ? strdup(title) : NULL;
    args->message = message ? strdup(message) : NULL;
    g_idle_add(idle_show_critical, args);
}

void hs_prx_linux_quit(void) {
    g_idle_add(idle_quit, NULL);
}

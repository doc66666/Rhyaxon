// Native GTK shell for the embedded, version-matched Rhyaxon workbench.
#include <gtk/gtk.h>
#include <webkit2/webkit2.h>
#include <stdio.h>
#include <string.h>

static char origin[128];
static GtkWindow *window;
static gboolean checking;
static int result;
static guint attempts;

static int choose(const char *op, const char *path) {
    if (!strcmp(op, "--folder")) {
        GtkWidget *dialog = gtk_file_chooser_dialog_new("选择工作目录", NULL,
            GTK_FILE_CHOOSER_ACTION_SELECT_FOLDER, "取消", GTK_RESPONSE_CANCEL,
            "选择", GTK_RESPONSE_ACCEPT, NULL);
        gtk_file_chooser_set_local_only(GTK_FILE_CHOOSER(dialog), TRUE);
        if (g_path_is_absolute(path))
            gtk_file_chooser_set_current_folder(GTK_FILE_CHOOSER(dialog), path);
        if (gtk_dialog_run(GTK_DIALOG(dialog)) == GTK_RESPONSE_ACCEPT) {
            g_autofree char *name = gtk_file_chooser_get_filename(GTK_FILE_CHOOSER(dialog));
            if (name) fputs(name, stdout);
        }
        gtk_widget_destroy(dialog);
        return 0;
    }
    if (strcmp(op, "--choose")) return 2;
    g_autoptr(GFile) file = g_file_new_for_path(path);
    GtkWidget *dialog = gtk_app_chooser_dialog_new(NULL, 0, file);
    int status = 0;
    if (gtk_dialog_run(GTK_DIALOG(dialog)) == GTK_RESPONSE_OK) {
        g_autoptr(GAppInfo) app = gtk_app_chooser_get_app_info(GTK_APP_CHOOSER(dialog));
        GList item = {.data = file};
        if (!app || !g_app_info_launch(app, &item, NULL, NULL)) status = 1;
    }
    gtk_widget_destroy(dialog);
    return status;
}

static gboolean navigate(WebKitWebView *view, WebKitPolicyDecision *decision,
                         WebKitPolicyDecisionType type, gpointer unused) {
    if (type != WEBKIT_POLICY_DECISION_TYPE_NAVIGATION_ACTION &&
        type != WEBKIT_POLICY_DECISION_TYPE_NEW_WINDOW_ACTION) return FALSE;
    WebKitNavigationAction *action = webkit_navigation_policy_decision_get_navigation_action(
        WEBKIT_NAVIGATION_POLICY_DECISION(decision));
    const char *uri = webkit_uri_request_get_uri(webkit_navigation_action_get_request(action));
    if (type == WEBKIT_POLICY_DECISION_TYPE_NAVIGATION_ACTION &&
        (g_str_has_prefix(uri, origin) || g_str_has_prefix(uri, "about:") ||
         g_str_has_prefix(uri, "blob:") || g_str_has_prefix(uri, "data:"))) return FALSE;
    if (webkit_navigation_action_is_user_gesture(action) &&
        (g_str_has_prefix(uri, "https://") || g_str_has_prefix(uri, "http://")))
        gtk_show_uri_on_window(window, uri, GDK_CURRENT_TIME, NULL);
    webkit_policy_decision_ignore(decision);
    return TRUE;
}

static gboolean save_file(WebKitDownload *download, const char *suggested, gpointer unused) {
    GtkWidget *dialog = gtk_file_chooser_dialog_new("另存为", window,
        GTK_FILE_CHOOSER_ACTION_SAVE, "取消", GTK_RESPONSE_CANCEL, "保存", GTK_RESPONSE_ACCEPT, NULL);
    GtkFileChooser *picker = GTK_FILE_CHOOSER(dialog);
    gtk_file_chooser_set_do_overwrite_confirmation(picker, TRUE);
    g_autofree char *name = g_path_get_basename(suggested);
    gtk_file_chooser_set_current_name(picker, name);
    if (gtk_dialog_run(GTK_DIALOG(dialog)) == GTK_RESPONSE_ACCEPT) {
        g_autofree char *uri = gtk_file_chooser_get_uri(picker);
        webkit_download_set_allow_overwrite(download, TRUE);
        webkit_download_set_destination(download, uri);
    } else webkit_download_cancel(download);
    gtk_widget_destroy(dialog);
    return TRUE;
}

static void download_started(WebKitWebContext *ctx, WebKitDownload *d, gpointer unused) {
    g_signal_connect(d, "decide-destination", G_CALLBACK(save_file), NULL);
}

static gboolean check_page(gpointer view);
static void inspected(GObject *obj, GAsyncResult *res, gpointer unused) {
    g_autoptr(GError) error = NULL;
    g_autoptr(JSCValue) value = webkit_web_view_evaluate_javascript_finish(WEBKIT_WEB_VIEW(obj), res, &error);
    if (value && jsc_value_is_string(value)) {
        g_autofree char *page = jsc_value_to_string(value);
        if (!strcmp(page, "contacts")) {
            g_print("PASS WebKitGTK contacts and code import\n");
            g_print("PASS WebKitGTK workbench\n");
            webkit_web_view_evaluate_javascript(WEBKIT_WEB_VIEW(obj),
                "document.getElementById('networkInvite').click()", -1, NULL, NULL, NULL, NULL, NULL);
        } else if (*page) {
            g_print("PASS WebKitGTK %s %dx%d\n", page,
                gtk_widget_get_allocated_width(GTK_WIDGET(obj)), gtk_widget_get_allocated_height(GTK_WIDGET(obj)));
            result = 0;
            gtk_main_quit();
            return;
        }
    }
    if (++attempts < 65) g_timeout_add(200, check_page, obj);
    else {
        g_printerr("Desktop did not initialize: %s\n", error ? error->message : "missing rendered view");
        gtk_main_quit();
    }
}

static gboolean check_page(gpointer view) {
    webkit_web_view_evaluate_javascript(WEBKIT_WEB_VIEW(view),
        "(()=>{const $=x=>document.querySelector(x);"
        "if (!window.rhyaxonLinux||!$('#signature svg')&&!$('#stationOpen'))return '';"
        "if ($('#manage:not([hidden])') && $('#members .member') && $('#current').textContent) {"
        " const sheet=$('#changeSheet');"
        " for(const button of ['#switchNetwork','#switchLight','#leaveNetwork','#members button']){"
        "   const b=$(button); if(!b){if(button==='#members button')continue;return ''}"
        "   b.click(); if(!sheet.open||!$('#impact').textContent)return '';"
        "   $('#stay').click(); if(sheet.open)return '';"
        " }return 'membership';}"
        "if ($('#lighthouseForm') && $('#note') && !$('#note').textContent.includes('正在读取')"
        " && !$('#note').classList.contains('error') && $('section:not([hidden]):not(#manage) form:not([hidden])'))return 'setup';"
        "if ($('#stationOpen') && $('#networkInvite') && $('#send svg') && document.body.innerText.includes('本机')){"
        " if(!window.checkingContacts){document.dispatchEvent(new Event('openpeople'));window.checkingContacts=true;return ''}"
        " const d=$('#people-search')?.closest('dialog');"
        " if(!d?.open||d.getAttribute('aria-busy')==='true')return '';"
        " d.querySelector('button[data-person=lookup]').click();"
        " if(!$('#people-invite')||!$('button[data-person=scan]'))return '';"
        " d.close();return 'contacts';}"
        "return ''})()", -1, NULL, NULL, NULL, inspected, NULL);
    return G_SOURCE_REMOVE;
}

static gboolean timeout(gpointer unused) {
    g_printerr("Timed out waiting for WebKitGTK\n");
    gtk_main_quit();
    return G_SOURCE_REMOVE;
}

int main(int argc, char **argv) {
    g_set_prgname("rhyaxon");
    g_set_application_name("潮生");
    if (!gtk_init_check(&argc, &argv)) {
        g_printerr("Cannot access the current X11 or Wayland display\n");
        return 1;
    }
    if (argc == 3) return choose(argv[1], argv[2]);
    checking = argc == 2 && !strcmp(argv[1], "--self-check");
    result = checking ? 1 : 0;
    char token[128];
    if (!fgets(origin, sizeof(origin), stdin) || !fgets(token, sizeof(token), stdin)) return 2;
    g_strchomp(origin);
    g_strchomp(token);
    if (!g_str_has_prefix(origin, "http://127.0.0.1:") || !*token) return 2;

    window = GTK_WINDOW(gtk_window_new(GTK_WINDOW_TOPLEVEL));
    gtk_window_set_title(window, "Rhyaxon · 潮生");
    gtk_window_set_icon_name(window, "rhyaxon");
    gtk_window_set_default_size(window, 1180, 780);
    gtk_window_set_position(window, GTK_WIN_POS_CENTER);
    g_object_set(gtk_settings_get_default(), "gtk-application-prefer-dark-theme", TRUE, NULL);
    g_autoptr(WebKitWebContext) ctx = webkit_web_context_new_ephemeral();
    webkit_web_context_set_sandbox_enabled(ctx, TRUE);
    WebKitWebView *view = WEBKIT_WEB_VIEW(webkit_web_view_new_with_context(ctx));
    WebKitSettings *settings = webkit_web_view_get_settings(view);
    webkit_settings_set_enable_write_console_messages_to_stdout(settings, checking);
    GdkRGBA bg = { 0.05, 0.055, 0.06, 1 };
    webkit_web_view_set_background_color(view, &bg);
    WebKitUserScript *script = webkit_user_script_new(
        "window.rhyaxonLinux=true", WEBKIT_USER_CONTENT_INJECT_TOP_FRAME,
        WEBKIT_USER_SCRIPT_INJECT_AT_DOCUMENT_START, NULL, NULL);
    webkit_user_content_manager_add_script(webkit_web_view_get_user_content_manager(view), script);
    webkit_user_script_unref(script);
    gtk_container_add(GTK_CONTAINER(window), GTK_WIDGET(view));
    g_signal_connect(window, "destroy", G_CALLBACK(gtk_main_quit), NULL);
    g_signal_connect(ctx, "download-started", G_CALLBACK(download_started), NULL);
    g_signal_connect(view, "decide-policy", G_CALLBACK(navigate), NULL);
    gtk_widget_show_all(GTK_WIDGET(window));
    g_autoptr(WebKitURIRequest) req = webkit_uri_request_new(origin);
    soup_message_headers_replace(webkit_uri_request_get_http_headers(req), "X-Rhyaxon-Window", token);
    webkit_web_view_load_request(view, req);
    if (checking) {
        g_timeout_add_seconds(25, timeout, NULL);
        g_timeout_add(350, check_page, view);
    }
    gtk_main();
    return result;
}

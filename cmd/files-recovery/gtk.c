//go:build !gtk3

#include "gtk.h"
#include "_cgo_export.h"

static void got_files(GObject *src, GAsyncResult *res, gpointer h) {
    const GValue *v = gdk_clipboard_read_value_finish(GDK_CLIPBOARD(src), res, NULL);
    if (v != NULL) {
        GSList *files = gdk_file_list_get_files(g_value_get_boxed(v));
        for (GSList *l = files; l != NULL; l = l->next) {
            char *path = g_file_get_path(l->data); // NULL: not on this computer
            if (path != NULL) clipboardFile((uintptr_t)h, path);
            g_free(path);
        }
        g_slist_free(files);
    }
    clipboardDone((uintptr_t)h);
}

static void got_image(GObject *src, GAsyncResult *res, gpointer h) {
    GdkTexture *t = gdk_clipboard_read_texture_finish(GDK_CLIPBOARD(src), res, NULL);
    if (t != NULL) {
        GBytes *png = gdk_texture_save_to_png_bytes(t);
        gsize n = 0;
        const void *data = g_bytes_get_data(png, &n);
        clipboardImage((uintptr_t)h, (void *)data, n);
        g_bytes_unref(png);
        g_object_unref(t);
    }
    clipboardDone((uintptr_t)h);
}

void read_clipboard(uintptr_t h) {
    GdkClipboard *c = gdk_display_get_clipboard(gdk_display_get_default());
    GdkContentFormats *f = gdk_content_formats_union_deserialize_gtypes(gdk_content_formats_ref(gdk_clipboard_get_formats(c)));
    if (gdk_content_formats_contain_gtype(f, GDK_TYPE_FILE_LIST))
        gdk_clipboard_read_value_async(c, GDK_TYPE_FILE_LIST, G_PRIORITY_DEFAULT, NULL, got_files, (gpointer)h);
    else if (gdk_content_formats_contain_gtype(f, GDK_TYPE_TEXTURE))
        gdk_clipboard_read_texture_async(c, NULL, got_image, (gpointer)h);
    else
        clipboardDone(h);
    gdk_content_formats_unref(f);
}

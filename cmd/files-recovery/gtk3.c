//go:build gtk3

// The clipboard for GTK 3 (Ubuntu 22.04). gtk.c is the same for GTK 4.

#include "gtk.h"
#include "_cgo_export.h"

static void got_image(GtkClipboard *c, GdkPixbuf *image, gpointer h) {
    gchar *png = NULL;
    gsize n = 0;
    if (image != NULL && gdk_pixbuf_save_to_buffer(image, &png, &n, "png", NULL, NULL)) {
        clipboardImage((uintptr_t)h, png, n);
        g_free(png);
    }
    clipboardDone((uintptr_t)h);
}

static void got_files(GtkClipboard *c, gchar **uris, gpointer h) {
    if (uris == NULL) {
        gtk_clipboard_request_image(c, got_image, h);
        return;
    }
    for (gchar **u = uris; *u != NULL; u++) {
        char *path = g_filename_from_uri(*u, NULL, NULL); // NULL: not on this computer
        if (path != NULL) clipboardFile((uintptr_t)h, path);
        g_free(path);
    }
    clipboardDone((uintptr_t)h);
}

void read_clipboard(uintptr_t h) {
    gtk_clipboard_request_uris(gtk_clipboard_get(GDK_SELECTION_CLIPBOARD), got_files, (gpointer)h);
}

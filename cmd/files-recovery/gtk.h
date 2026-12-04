#include <stdint.h>
#include <gtk/gtk.h>

// Reads the files or the image on the clipboard. Reports them to clipboardFile
// and clipboardImage, and then calls clipboardDone(h). Only on the GTK thread.
void read_clipboard(uintptr_t h);

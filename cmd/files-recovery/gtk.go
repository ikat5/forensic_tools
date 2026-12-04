package main

// What Wails v3.1.0 does not offer, straight from GTK.

/*
#cgo !gtk3 pkg-config: gtk4
#cgo gtk3 pkg-config: gtk+-3.0
#include <stdlib.h>
#include "gtk.h"
*/
import "C"

import (
	"context"
	"runtime/cgo"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// setTitle names the window for the overview and the window switcher. Wails
// ignores Title on a frameless window.
func setTitle(win *application.WebviewWindow, title string) {
	application.InvokeSync(func() {
		p := win.NativeWindow()
		if p == nil {
			return
		}
		t := C.CString(title)
		defer C.free(unsafe.Pointer(t))
		C.gtk_window_set_title((*C.GtkWindow)(p), t)
	})
}

// downloadsDir is ~/Downloads, or what the user's language calls it.
func downloadsDir() string {
	if d := C.g_get_user_special_dir(C.G_USER_DIRECTORY_DOWNLOAD); d != nil {
		return C.GoString(d)
	}
	return C.GoString(C.g_get_home_dir())
}

type clipboard struct {
	files []string
	png   []byte
	done  chan struct{}
}

// readClipboard returns the files or the image that another program copied.
// WebKitGTK shows neither to the page when the user pastes.
func readClipboard(ctx context.Context) (files []string, png []byte, err error) {
	c := &clipboard{done: make(chan struct{})}
	application.InvokeSync(func() { C.read_clipboard(C.uintptr_t(cgo.NewHandle(c))) })
	select {
	case <-c.done:
		return c.files, c.png, nil
	case <-ctx.Done(): // the other program does not answer
		return nil, nil, ctx.Err()
	}
}

//export clipboardFile
func clipboardFile(h C.uintptr_t, path *C.char) {
	c := cgo.Handle(h).Value().(*clipboard)
	c.files = append(c.files, C.GoString(path))
}

//export clipboardImage
func clipboardImage(h C.uintptr_t, data unsafe.Pointer, n C.gsize) {
	cgo.Handle(h).Value().(*clipboard).png = C.GoBytes(data, C.int(n))
}

//export clipboardDone
func clipboardDone(h C.uintptr_t) {
	close(cgo.Handle(h).Value().(*clipboard).done)
	cgo.Handle(h).Delete()
}

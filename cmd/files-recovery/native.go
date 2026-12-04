package main

import (
	"context"
	"strconv"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

// native is what the server asks of the desktop (desktop.Native).
type native struct {
	gui      *application.App
	win      *application.WebviewWindow
	notifier *notifications.NotificationService
	sent     atomic.Int64
}

func (n *native) Clipboard(ctx context.Context) ([]string, []byte, error) { return readClipboard(ctx) }

func (n *native) ChooseFiles(title string) ([]string, error) {
	return n.gui.Dialog.OpenFile().CanChooseFiles(true).SetTitle(title).AttachToWindow(n.win).PromptForMultipleSelection()
}

func (n *native) ChooseFolder(title string) (string, error) {
	return n.gui.Dialog.OpenFile().CanChooseFiles(false).CanChooseDirectories(true).CanCreateDirectories(true).
		SetTitle(title).SetDirectory(downloadsDir()).AttachToWindow(n.win).PromptForSingleSelection()
}

func (n *native) SaveFile(title, name string) (string, error) {
	d := n.gui.Dialog.SaveFile()
	d.SetOptions(&application.SaveFileDialogOptions{Title: title, Directory: downloadsDir(), Filename: name, Window: n.win, CanCreateDirectories: true})
	return d.PromptForSingleSelection()
}

func (n *native) Notify(title, body string) error {
	if n.win.IsFocused() {
		return nil
	}
	return n.notifier.SendNotification(notifications.NotificationOptions{ID: strconv.FormatInt(n.sent.Add(1), 10), Title: title, Body: body})
}

// Package app is the application behind the user interface: one service per
// area (Files, Trash, Recover, Disk). The HTTP handlers of internal/httpapi
// call it, and those serve both the desktop window and the developer web
// server, so the logic lives in one place.
package app

import (
	"os"

	"recovery-lab/internal/recovery"
	"recovery-lab/internal/storage"
	"recovery-lab/internal/vfs"
)

// App is one open virtual disk with its services.
type App struct {
	Files   *Files
	Trash   *Trash
	Recover *Recover
	Disk    *Disk
}

// Open opens the disk of c. Create it first with Prepare.
func Open(c Config) (*App, error) {
	fsys, err := vfs.Open(c.Image, c.State)
	if err != nil {
		return nil, err
	}
	st, src := storage.VirtualDisk{FS: fsys}, storage.NewImageSource(c.Image)
	rec := &Recover{recovery.New(fsys, src), src}
	return &App{Files: &Files{st, rec}, Trash: &Trash{st}, Recover: rec, Disk: &Disk{st}}, nil
}

// OpenSource opens the file of any page and returns it with its name. The caller closes it.
func (a *App) OpenSource(s Source) (*os.File, string, error) {
	switch s.Kind {
	case vfs.KindFS:
		return a.Files.Open(s.Path)
	case vfs.KindTrash:
		return a.Trash.Open(s.ID)
	case KindRecovered:
		f, it, err := a.Recover.Open(s.ScanID, s.ID)
		return f, it.Name, err
	}
	return nil, "", BadRequest("unknown source kind %q", s.Kind)
}

// Close ends running scans and removes their folders.
func (a *App) Close() {
	a.Recover.Close()
	a.Recover.src.Close()
}

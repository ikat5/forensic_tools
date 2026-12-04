// Package app is the application behind the user interface: one service per
// area (Files, Trash, Recover, Disk). The HTTP handlers of internal/httpapi
// call it, and those serve both the desktop window and the developer web
// server, so the logic lives in one place.
package app

import (
	"recovery-lab/internal/recovery"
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
	rec := &Recover{recovery.New(fsys)}
	return &App{Files: &Files{fsys, rec}, Trash: &Trash{fsys}, Recover: rec, Disk: &Disk{fsys}}, nil
}

// Close ends running scans and removes their folders.
func (a *App) Close() { a.Recover.Close() }

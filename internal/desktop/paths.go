// Package desktop is the part of the desktop app that does not need a
// window: where its files live, its settings, and the requests that only
// exist in the desktop app. cmd/files-recovery adds the window around it.
package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"recovery-lab/internal/app"
)

const dirName = "files-recovery"

// tempPrefix starts the name of the one temp folder of a run. The process id follows.
const tempPrefix = "files-recovery-"

// DataDir is ~/.local/share/files-recovery ($XDG_DATA_HOME if it is set).
func DataDir() (string, error) {
	if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return filepath.Join(d, dirName), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", dirName), nil
}

// SettingsFile is ~/.config/files-recovery/settings.json ($XDG_CONFIG_HOME if it is set).
func SettingsFile() (string, error) {
	d, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, dirName, "settings.json"), nil
}

// DiskPaths fills in the paths of c: the user's virtual disk, or the image
// that a developer chose with --image.
func DiskPaths(c *app.Config) error {
	if c.Image != "" {
		c.State = app.StatePath(c.Image)
		return nil
	}
	d, err := DataDir()
	if err != nil {
		return err
	}
	c.Image, c.State = filepath.Join(d, "virtual-disk.img"), filepath.Join(d, "state.json")
	return nil
}

// userTemp is the TMPDIR that programs we start should get.
var userTemp = os.TempDir()

// UseTempDir gives this run its own temp folder, for scans and file copies
// too, and returns the function that removes it. Folders that a crashed run
// left behind are removed first. A folder of a running process stays: the
// single-instance check only covers one login session.
func UseTempDir() (cleanup func(), err error) {
	old, _ := filepath.Glob(filepath.Join(os.TempDir(), tempPrefix+"*"))
	for _, d := range old {
		pid, _, _ := strings.Cut(strings.TrimPrefix(filepath.Base(d), tempPrefix), "-")
		if _, err := os.Stat("/proc/" + pid); pid != "" && err == nil {
			continue
		}
		os.RemoveAll(d) // best effort: another user's folder stays
	}
	dir, err := os.MkdirTemp("", fmt.Sprintf("%s%d-*", tempPrefix, os.Getpid()))
	if err != nil {
		return nil, err
	}
	if err := os.Setenv("TMPDIR", dir); err != nil {
		return nil, err
	}
	return func() { os.RemoveAll(dir) }, nil
}

// Wayland reports whether GTK shows the window through Wayland, not X11.
func Wayland() bool {
	return os.Getenv("WAYLAND_DISPLAY") != "" && !strings.HasPrefix(os.Getenv("GDK_BACKEND"), "x11")
}

package app

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"recovery-lab/internal/disk"
	"recovery-lab/internal/storage"
	"recovery-lab/internal/vfs"
)

// Disk is the virtual disk itself.
type Disk struct{ st storage.Storage }

// Info returns the size, free space, UUID and generation of the disk.
func (s *Disk) Info() (vfs.DiskInfo, error) { return s.st.Usage() }

// homeFolders are created in a new image, as in a fresh Ubuntu home.
var homeFolders = []string{"Desktop", "Documents", "Downloads", "Music", "Pictures", "Public", "Templates", "Videos"}

// Config says which disk to open and how to create it.
type Config struct {
	Storage string // where the files live: storage.Virtual (also if empty)
	Image   string // the ext4 image
	State   string // its state file, outside the image
	SizeMB  int    // used only when creating
	Reset   bool   // delete the image and its state first
	Seed    string // optional host folder whose files are copied into the home folders of a new disk
}

// StatePath is the state file next to the image: disk/web.img → disk/web-state.json.
func StatePath(img string) string {
	return strings.TrimSuffix(img, filepath.Ext(img)) + "-state.json"
}

// Prepare creates the image if it is missing (or on Reset): a skeleton
// home in a temp folder, seed files sorted into it by type, then mke2fs -d.
func Prepare(c Config) error {
	if c.Storage != "" && c.Storage != storage.Virtual {
		return fmt.Errorf("unknown storage %q: only %q exists", c.Storage, storage.Virtual)
	}
	if filepath.Base(c.Image) == "lab.img" {
		return errors.New("refusing to use lab.img: the CLI lab image must stay untouched")
	}
	if !disk.Available() {
		return errors.New("debugfs and mke2fs are needed: install e2fsprogs")
	}
	if c.Reset {
		for _, p := range []string{c.Image, c.State} {
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	if _, err := os.Stat(c.Image); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(c.Image), 0o755); err != nil {
		return err
	}
	skel, err := os.MkdirTemp("", "recovery-lab-skel-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(skel)
	for _, d := range homeFolders {
		if err := os.Mkdir(filepath.Join(skel, d), 0o755); err != nil {
			return err
		}
	}
	if c.Seed != "" {
		if err := seedFiles(c.Seed, skel); err != nil {
			return fmt.Errorf("seed %s: %w", c.Seed, err)
		}
	}
	// created under another name, so quitting halfway never leaves a broken disk behind
	tmp := c.Image + ".new"
	if err := os.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := disk.Create(tmp, c.SizeMB, skel); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, c.Image)
}

// seedFolder is the home folder a seed file goes to.
func seedFolder(name string) string {
	switch vfs.TypeOf(name, false) {
	case "image":
		return "Pictures"
	case "audio":
		return "Music"
	case "video":
		return "Videos"
	case "pdf", "document", "sheet", "slides":
		return "Documents"
	}
	return "Downloads"
}

// seedFiles copies the regular files at the top of dir into the skeleton.
// shortcut: subfolders of the seed folder are skipped; copy them too if seeds ever need structure.
func seedFiles(dir, skel string) error {
	es, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range es {
		if !e.Type().IsRegular() {
			continue
		}
		name := vfs.Sanitize(e.Name())
		if err := copyFile(filepath.Join(dir, e.Name()), filepath.Join(skel, seedFolder(name), name)); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

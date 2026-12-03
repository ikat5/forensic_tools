package vfs

import (
	"errors"
	"path"
	"strings"

	"recovery-lab/internal/disk"
)

// Hooks used by internal/recovery.

// WithLock runs fn under the one disk mutex, with the image path and the
// current generation. fn must only read the image (the scanner does); the
// generation is not bumped.
func (f *FS) WithLock(fn func(img string, gen uint64) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fn(f.img, f.gen.Load())
}

// Snapshot is the state of the disk that a scan compares its finds with.
type Snapshot struct {
	Image string
	Gen   uint64
	// Live maps the SHA-256 of every live or trashed file to where it is: its
	// path, or "<original path> (in Trash)".
	Live     map[string]string
	Log      []DeletedEntry // oldest first
	Restored map[string]bool
}

// WithSnapshot runs fn under the one disk mutex, like WithLock, with a
// Snapshot taken under the same lock. Missing hashes (seeded files) are
// computed once and stored.
func (f *FS) WithSnapshot(fn func(Snapshot) error) (err error) {
	defer f.begin()(&err)
	s := Snapshot{Image: f.img, Gen: f.gen.Load(), Live: map[string]string{},
		Log: append([]DeletedEntry(nil), f.st.DeletedLog...), Restored: f.restored()}
	if err := f.walkHashes("/", "/", "", s.Live); err != nil {
		return err
	}
	return fn(s)
}

func (f *FS) walkHashes(phys, logical, suffix string, m map[string]string) error {
	es, err := disk.List(f.img, phys)
	if err != nil {
		return err
	}
	for _, e := range es {
		cp, cl, cs := path.Join(phys, e.Name), path.Join(logical, e.Name), suffix
		switch {
		case strings.HasPrefix(e.Name, tmpPrefix), phys == "/" && e.Name == "lost+found":
			continue
		case strings.HasPrefix(e.Name, trashPrefix):
			r := f.trashByID(strings.TrimPrefix(e.Name, trashPrefix))
			if r == nil || r.physPath() != cp {
				continue
			}
			cl, cs = r.OrigPath(), " (in Trash)"
		}
		if e.IsDir {
			if err := f.walkHashes(cp, cl, cs, m); err != nil {
				return err
			}
			continue
		}
		meta := f.st.Files[inoKey(e.Inode)]
		if meta == nil {
			meta = &FileMeta{Size: e.Size, Created: now()}
			f.st.Files[inoKey(e.Inode)] = meta
		}
		if meta.SHA256 == "" {
			if meta.SHA256, err = f.hashImage(cp); err != nil {
				return err
			}
		}
		if _, ok := m[meta.SHA256]; !ok {
			m[meta.SHA256] = cl + cs
		}
	}
	return nil
}

// ImportItem is one host file for Import.
type ImportItem struct {
	HostPath string // absolute host path
	Dir      string // destination folder; missing folders are created
	Name     string // sanitized; "name (recovered).ext" if taken
}

// Import writes recovered host files into the image in one locked call (one
// generation bump), creating missing folders, and marks their hashes as
// restored. It returns the new paths.
func (f *FS) Import(items []ImportItem) (paths []string, err error) {
	for i := range items {
		if items[i].Dir, err = CleanPath(items[i].Dir); err != nil {
			return nil, err
		}
	}
	defer f.begin()(&err)
	for _, it := range items {
		if err := f.mkdirAll(it.Dir); err != nil {
			return paths, err
		}
		taken, err := f.names(it.Dir)
		if err != nil {
			return paths, err
		}
		name := Sanitize(it.Name)
		if taken[name] {
			name = unique(taken, name, false, "recovered", 1)
		}
		ino, err := f.importFile(it.HostPath, it.Dir, name)
		if err != nil {
			return paths, err
		}
		f.markRestored(f.st.Files[inoKey(ino)].SHA256)
		f.addRecent(path.Join(it.Dir, name))
		paths = append(paths, path.Join(it.Dir, name))
	}
	return paths, nil
}

// mkdirAll creates dir and any missing parents.
func (f *FS) mkdirAll(dir string) error {
	if dir == "/" {
		return nil
	}
	err := f.requireDir(dir)
	if !errors.Is(err, ErrNotFound) {
		return err // nil (exists) or a real error such as ErrNotDir
	}
	if err := f.mkdirAll(path.Dir(dir)); err != nil {
		return err
	}
	return f.mkdir(path.Dir(dir), path.Base(dir))
}

// Restored returns the hashes of files restored from the Recover page that
// have not been deleted again.
func (f *FS) Restored() map[string]bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.restored()
}

func (f *FS) restored() map[string]bool {
	m := make(map[string]bool, len(f.st.Restored))
	for _, s := range f.st.Restored {
		m[s] = true
	}
	return m
}

func (f *FS) markRestored(sha string) {
	for _, s := range f.st.Restored {
		if s == sha {
			return
		}
	}
	f.st.Restored = append(f.st.Restored, sha)
}

// unmarkRestored runs when a file is deleted again, so a later scan shows it.
func (f *FS) unmarkRestored(sha string) {
	for i, s := range f.st.Restored {
		if s == sha {
			f.st.Restored = append(f.st.Restored[:i], f.st.Restored[i+1:]...)
			return
		}
	}
}

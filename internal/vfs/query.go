package vfs

import (
	"fmt"
	"path"
	"strings"

	"recovery-lab/internal/disk"
)

// DiskInfo is what GET /api/disk reports.
type DiskInfo struct {
	Total      int64  `json:"total"`
	Free       int64  `json:"free"`
	Used       int64  `json:"used"`
	Image      string `json:"image"`
	UUID       string `json:"uuid"`
	Generation uint64 `json:"generation"`
}

// Disk returns the size, free space, UUID and generation of the image.
func (f *FS) Disk() (DiskInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	total, free, err := disk.Usage(f.img)
	if err != nil {
		return DiskInfo{}, err
	}
	return DiskInfo{Total: total, Free: free, Used: total - free, Image: f.img,
		UUID: f.st.FSUUID, Generation: f.gen.Load()}, nil
}

// Dump copies the file p out of the image to hostPath.
func (f *FS) Dump(p, hostPath string) error {
	p, err := CleanPath(p)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	in, err := disk.Stat(f.img, p)
	if err != nil {
		return err
	}
	if in.IsDir {
		return fmt.Errorf("%w: %s", ErrIsDir, p)
	}
	return disk.Dump(f.img, p, hostPath)
}

// DumpTrash copies a trashed file out to hostPath and returns its record.
func (f *FS) DumpTrash(id, hostPath string) (TrashRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.trashByID(id)
	if r == nil {
		return TrashRecord{}, fmt.Errorf("%w: trash item %s", ErrNotFound, id)
	}
	if r.IsDir {
		return TrashRecord{}, fmt.Errorf("%w: %s", ErrIsDir, r.OrigName)
	}
	return *r, disk.Dump(f.img, r.physPath(), hostPath)
}

const maxRecent = 50

// addRecent puts the file p at the top of Recent. f.mu must be held.
func (f *FS) addRecent(p string) {
	out := []string{p}
	for _, q := range f.st.Recent {
		if q != p && len(out) < maxRecent {
			out = append(out, q)
		}
	}
	f.st.Recent = out
}

// Recent returns recently added, saved or pasted files that still exist,
// newest first. Paths that moved or were deleted are skipped.
func (f *FS) Recent() ([]Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []Entry{}
	for _, p := range f.st.Recent {
		in, err := disk.Stat(f.img, p)
		if err != nil || in.IsDir {
			continue
		}
		e := Entry{Name: path.Base(p), Path: p, Size: in.Size, Inode: in.Inode, Mtime: in.Mtime.UTC(),
			Type: TypeOf(p, false)}
		if m := f.st.Files[inoKey(in.Inode)]; m != nil {
			e.Starred = m.Starred
		}
		out = append(out, e)
	}
	return out, nil
}

// Starred returns every starred item.
func (f *FS) Starred() ([]Entry, error) {
	return f.find("/", func(e Entry) bool { return e.Starred })
}

// maxSearch caps search results.
const maxSearch = 500

// Search returns items under root whose name contains q (case-insensitive).
func (f *FS) Search(root, q string) ([]Entry, error) {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return []Entry{}, nil
	}
	return f.find(root, func(e Entry) bool { return strings.Contains(strings.ToLower(e.Name), q) })
}

// find walks the visible tree under root and returns matching items.
func (f *FS) find(root string, match func(Entry) bool) ([]Entry, error) {
	root, err := CleanPath(root)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.requireDir(root); err != nil {
		return nil, err
	}
	out := []Entry{}
	var walk func(dir string, depth int) error
	walk = func(dir string, depth int) error {
		es, err := f.list(dir, false)
		if err != nil {
			return err
		}
		for _, e := range es {
			if len(out) >= maxSearch {
				return nil
			}
			if match(e) {
				out = append(out, e)
			}
			if e.IsDir && depth < MaxDepth {
				if err := walk(e.Path, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return out, walk(root, strings.Count(root, "/"))
}

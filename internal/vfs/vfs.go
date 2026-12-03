// Package vfs is the file manager behind the web app. It works on the ext4
// image only through internal/disk, keeps its metadata (hashes, stars, the
// Trash, the deleted-file log) in a state file outside the image, and holds
// the one mutex that serialises every disk operation.
//
// Paths are absolute inside the image; "/" is shown to the user as Home.
package vfs

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"recovery-lab/internal/disk"
	"recovery-lab/internal/ext4"
)

// Errors. The disk errors are re-exported so callers need only this package.
var (
	ErrInvalidName   = errors.New("invalid name")
	ErrInvalidPath   = errors.New("invalid path")
	ErrNotDir        = errors.New("not a folder")
	ErrIsDir         = errors.New("is a folder")
	ErrIntoItself    = errors.New("cannot paste a folder into itself")
	ErrParentTrashed = errors.New("the parent folder is in the Trash")
	ErrNotFound      = disk.ErrNotFound
	ErrExists        = disk.ErrExists
	ErrNoSpace       = disk.ErrNoSpace
	ErrNotEmpty      = disk.ErrNotEmpty
	ErrInvalidArg    = disk.ErrInvalidArg // e.g. a bad paste source or policy
)

// FS is one virtual disk plus its state file. All methods are safe for
// concurrent use; they run one at a time.
type FS struct {
	mu        sync.Mutex
	img       string
	stateFile string
	st        *State
	gen       atomic.Uint64
	dirty     bool // the image changed during the current call
}

// Open opens the image img with the state file stateFile. A state file made
// for another filesystem (different UUID) is replaced by a fresh state.
func Open(img, stateFile string) (*FS, error) {
	uuid, err := disk.UUID(img)
	if err != nil {
		return nil, err
	}
	st, err := loadState(stateFile, uuid)
	if err != nil {
		return nil, err
	}
	return &FS{img: img, stateFile: stateFile, st: st}, nil
}

// Image returns the image path.
func (f *FS) Image() string { return f.img }

// Generation returns a counter that grows after every write to the image.
// A scan made at an older generation is stale. It never waits for the disk
// mutex, which a deep scan holds for a long time.
func (f *FS) Generation() uint64 { return f.gen.Load() }

// begin locks f for a call that may change it. Use as
// `defer f.begin()(&err)`: on return it bumps the generation if the image
// changed, saves the state and unlocks.
func (f *FS) begin() func(*error) {
	f.mu.Lock()
	return func(errp *error) {
		if f.dirty {
			f.gen.Add(1)
			f.dirty = false
		}
		if err := saveState(f.stateFile, f.st); err != nil && *errp == nil {
			*errp = err
		}
		f.mu.Unlock()
	}
}

// Entry is one item in a folder listing.
type Entry struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	IsDir   bool      `json:"isDir"`
	Size    int64     `json:"size"`
	Inode   uint32    `json:"inode"`
	Mtime   time.Time `json:"mtime"`
	Type    string    `json:"type"`
	Starred bool      `json:"starred"`

	ChildCount int `json:"childCount"` // visible items in a folder (List only)
}

// hidden reports whether a name stays out of listings. Internal names and
// lost+found are always hidden; dot-names only unless showHidden (Ctrl+H).
func hidden(dir, name string, showHidden bool) bool {
	switch {
	case strings.HasPrefix(name, trashPrefix), strings.HasPrefix(name, tmpPrefix):
		return true
	case dir == "/" && name == "lost+found":
		return true
	}
	return name[0] == '.' && !showHidden
}

// List returns the visible items of dir: folders first, then files, A-Z.
func (f *FS) List(dir string, showHidden bool) ([]Entry, error) {
	dir, err := CleanPath(dir)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.requireDir(dir); err != nil {
		return nil, err
	}
	out, err := f.list(dir, showHidden)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if !out[i].IsDir {
			continue
		}
		kids, err := disk.List(f.img, out[i].Path)
		if err != nil {
			return nil, err
		}
		for _, k := range kids {
			if !hidden(out[i].Path, k.Name, showHidden) {
				out[i].ChildCount++
			}
		}
	}
	return out, nil
}

// list returns the visible items of the folder dir, sorted. f.mu must be held.
func (f *FS) list(dir string, showHidden bool) ([]Entry, error) {
	es, err := disk.List(f.img, dir)
	if err != nil {
		return nil, err
	}
	mt := f.mtimes(es)
	out := make([]Entry, 0, len(es))
	for _, e := range es {
		if hidden(dir, e.Name, showHidden) {
			continue
		}
		en := Entry{Name: e.Name, Path: path.Join(dir, e.Name), IsDir: e.IsDir, Size: e.Size,
			Inode: e.Inode, Mtime: mt[e.Inode], Type: TypeOf(e.Name, e.IsDir)}
		if m := f.st.Files[inoKey(e.Inode)]; m != nil {
			en.Starred = m.Starred
		}
		out = append(out, en)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// mtimes reads the inodes of es straight from the image (one file read each,
// instead of one debugfs run each). Errors only leave an mtime blank.
func (f *FS) mtimes(es []disk.Entry) map[uint32]time.Time {
	m := map[uint32]time.Time{}
	dev, err := ext4.Open(f.img)
	if err != nil {
		return m
	}
	defer dev.Close()
	gds, err := dev.GroupDescs()
	if err != nil {
		return m
	}
	for _, e := range es {
		if in, err := dev.ReadInode(e.Inode, gds); err == nil {
			m[e.Inode] = time.Unix(int64(in.Mtime), 0).UTC()
		}
	}
	return m
}

// Info is what the Properties dialog shows.
type Info struct {
	Entry
	SHA256  string    `json:"sha256,omitempty"`
	Created time.Time `json:"created"`
}

// Info returns the properties of p, computing its SHA-256 if unknown
// (files that came with the seed folder).
func (f *FS) Info(p string) (info Info, err error) {
	if p, err = CleanPath(p); err != nil {
		return info, err
	}
	defer f.begin()(&err)
	in, err := disk.Stat(f.img, p)
	if err != nil {
		return info, err
	}
	name := path.Base(p)
	if p == "/" {
		name = "Home"
	}
	info.Entry = Entry{Name: name, Path: p, IsDir: in.IsDir, Size: in.Size, Inode: in.Inode,
		Mtime: in.Mtime.UTC(), Type: TypeOf(name, in.IsDir)}
	m := f.st.Files[inoKey(in.Inode)]
	if m == nil && !in.IsDir {
		m = &FileMeta{Size: in.Size, Created: in.Mtime.UTC()}
		f.st.Files[inoKey(in.Inode)] = m
	}
	if m != nil {
		if !in.IsDir && m.SHA256 == "" {
			if m.SHA256, err = f.hashImage(p); err != nil {
				return info, err
			}
		}
		info.SHA256, info.Created, info.Starred = m.SHA256, m.Created, m.Starred
	}
	return info, nil
}

// Mkdir creates the folder dir/name and returns its path.
func (f *FS) Mkdir(dir, name string) (p string, err error) {
	if err = ValidName(name); err != nil {
		return "", err
	}
	if dir, err = CleanPath(dir); err != nil {
		return "", err
	}
	defer f.begin()(&err)
	if err = f.requireDir(dir); err != nil {
		return "", err
	}
	if err = f.mkdir(dir, name); err != nil {
		return "", err
	}
	return path.Join(dir, name), nil
}

// NewFile creates an empty file, choosing "name (2).ext" if name is taken
// (as Ubuntu does for New Document), and returns its path.
func (f *FS) NewFile(dir, name string) (string, error) {
	if err := ValidName(name); err != nil {
		return "", err
	}
	return f.Upload(dir, name, strings.NewReader(""))
}

// Upload stores r as dir/name. The name is sanitized, not rejected, and a
// taken name becomes "name (2).ext". It returns the final path.
func (f *FS) Upload(dir, name string, r io.Reader) (p string, err error) {
	if dir, err = CleanPath(dir); err != nil {
		return "", err
	}
	name = Sanitize(name)
	host, err := writeTemp(r) // outside the lock: uploads can be slow
	if err != nil {
		return "", err
	}
	defer os.Remove(host)

	defer f.begin()(&err)
	if err = f.requireDir(dir); err != nil {
		return "", err
	}
	taken, err := f.names(dir)
	if err != nil {
		return "", err
	}
	if taken[name] {
		name = unique(taken, name, false, "", 2)
	}
	if _, err = f.importFile(host, dir, name); err != nil {
		return "", err
	}
	f.addRecent(path.Join(dir, name))
	return path.Join(dir, name), nil
}

// Rename renames p to newName in the same folder and returns the new path.
func (f *FS) Rename(p, newName string) (np string, err error) {
	if err = ValidName(newName); err != nil {
		return "", err
	}
	if p, err = mutablePath(p); err != nil {
		return "", err
	}
	defer f.begin()(&err)
	in, err := disk.Stat(f.img, p)
	if err != nil {
		return "", err
	}
	dir := path.Dir(p)
	np = path.Join(dir, newName)
	if err = f.rename(dir, path.Base(p), newName); err != nil {
		return "", err
	}
	if in.IsDir {
		f.rebase(p, np, p, np)
	}
	return np, nil
}

// Star sets or clears the star on p.
func (f *FS) Star(p string, on bool) (err error) {
	if p, err = CleanPath(p); err != nil {
		return err
	}
	defer f.begin()(&err)
	in, err := disk.Stat(f.img, p)
	if err != nil {
		return err
	}
	m := f.st.Files[inoKey(in.Inode)]
	if m == nil {
		m = &FileMeta{Size: in.Size, Created: in.Mtime.UTC()}
		f.st.Files[inoKey(in.Inode)] = m
	}
	m.Starred = on
	return nil
}

// SaveText saves data as the file p, like a real editor: the new content is
// written as a new file, the old one is removed (and logged as deleted),
// then the new file takes its name. A missing p is created.
func (f *FS) SaveText(p string, data []byte) (err error) {
	if p, err = mutablePath(p); err != nil {
		return err
	}
	host, err := writeTemp(strings.NewReader(string(data)))
	if err != nil {
		return err
	}
	defer os.Remove(host)

	defer f.begin()(&err)
	defer func() { // runs before begin's closure saves the state
		if err == nil {
			f.addRecent(p)
		}
	}()
	dir, name := path.Dir(p), path.Base(p)
	if err = f.requireDir(dir); err != nil {
		return err
	}
	old, err := disk.Stat(f.img, p)
	if errors.Is(err, ErrNotFound) {
		_, err = f.importFile(host, dir, name)
		return err
	}
	if err != nil {
		return err
	}
	if old.IsDir {
		return fmt.Errorf("%w: %s", ErrIsDir, p)
	}
	tmpName := tmpPrefix + randHex(6)
	ino, err := f.importFile(host, dir, tmpName)
	if err != nil {
		return err
	}
	if prev := f.st.Files[inoKey(old.Inode)]; prev != nil {
		f.st.Files[inoKey(ino)].Created = prev.Created
		f.st.Files[inoKey(ino)].Starred = prev.Starred
	}
	if err = f.deleteFile(p, p, old.Inode, old.Size); err != nil {
		f.remove(path.Join(dir, tmpName)) // best effort: drop the unused new copy
		delete(f.st.Files, inoKey(ino))
		return err
	}
	return f.rename(dir, tmpName, name)
}

// ---------------------------------------------------------------- helpers

// mutablePath is CleanPath that also refuses Home and lost+found.
func mutablePath(p string) (string, error) {
	p, err := CleanPath(p)
	if err != nil {
		return "", err
	}
	if p == "/" || p == "/lost+found" {
		return "", fmt.Errorf("%w: %s cannot be changed", ErrInvalidPath, p)
	}
	return p, nil
}

func (f *FS) requireDir(dir string) error {
	in, err := disk.Stat(f.img, dir)
	if err != nil {
		return err
	}
	if !in.IsDir {
		return fmt.Errorf("%w: %s", ErrNotDir, dir)
	}
	return nil
}

// names returns every name in dir, hidden ones included.
func (f *FS) names(dir string) (map[string]bool, error) {
	es, err := disk.List(f.img, dir)
	if err != nil {
		return nil, err
	}
	m := make(map[string]bool, len(es))
	for _, e := range es {
		m[e.Name] = true
	}
	return m, nil
}

// importFile writes a host file into the image and records its hash.
func (f *FS) importFile(host, dir, name string) (uint32, error) {
	sum, size, err := hashHost(host)
	if err != nil {
		return 0, err
	}
	ino, err := f.write(host, dir, name)
	if err != nil {
		return 0, err
	}
	f.st.Files[inoKey(ino)] = &FileMeta{SHA256: sum, Size: size, Created: now()}
	return ino, nil
}

// hashImage returns the SHA-256 of the image file p.
func (f *FS) hashImage(p string) (string, error) {
	tmp, err := tempFile()
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp)
	if err := disk.Dump(f.img, p, tmp); err != nil {
		return "", err
	}
	sum, _, err := hashHost(tmp)
	return sum, err
}

// Every write to the image goes through these, so the generation is bumped.
func (f *FS) mkdir(dir, name string) error  { f.dirty = true; return disk.Mkdir(f.img, dir, name) }
func (f *FS) rename(dir, o, n string) error { f.dirty = true; return disk.Rename(f.img, dir, o, n) }
func (f *FS) remove(p string) error         { f.dirty = true; return disk.Remove(f.img, p) }
func (f *FS) rmdir(p string) error          { f.dirty = true; return disk.Rmdir(f.img, p) }
func (f *FS) moveFile(src, name, dst string) error {
	f.dirty = true
	return disk.MoveFile(f.img, src, name, dst)
}
func (f *FS) write(host, dir, name string) (uint32, error) {
	f.dirty = true
	return disk.Write(f.img, host, dir, name)
}

func now() time.Time { return time.Now().UTC().Truncate(time.Second) }

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// tempFile makes an empty file under os.TempDir; the caller removes it.
func tempFile() (string, error) {
	t, err := os.CreateTemp("", "recovery-lab-vfs-*")
	if err != nil {
		return "", err
	}
	return t.Name(), t.Close()
}

// writeTemp copies r into a new temp file and returns its path.
func writeTemp(r io.Reader) (string, error) {
	t, err := os.CreateTemp("", "recovery-lab-vfs-*")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(t, r)
	if cerr := t.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(t.Name())
		return "", err
	}
	return t.Name(), nil
}

func hashHost(p string) (string, int64, error) {
	fh, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer fh.Close()
	h := sha256.New()
	n, err := io.Copy(h, fh)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

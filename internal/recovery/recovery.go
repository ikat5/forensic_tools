// Package recovery runs the forensic scanner on the web app's disk and turns
// its results into Recover-page items: typed for the dropdown, named from the
// deleted log, ordered most recently deleted first, and honestly labelled
// identical, damaged or unknown.
//
// Recovered files are written to a host folder under os.TempDir(), never
// into the image, until the user restores or pastes them.
package recovery

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sync"
	"time"

	"recovery-lab/internal/ext4"
	"recovery-lab/internal/storage"
	"recovery-lab/internal/vfs"
)

// Errors.
var (
	ErrStaleScan   = errors.New("the disk changed since this scan; scan again")
	ErrUnknownType = errors.New("unknown file type")
	ErrCancelled   = errors.New("the scan was cancelled")
	ErrNotFound    = vfs.ErrNotFound
)

// TypeDef is one entry of the Recover dropdown.
type TypeDef struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// Types is the dropdown, in display order.
var Types = []TypeDef{
	{"all", "All Files"}, {"image", "Images"}, {"pdf", "PDFs"}, {"document", "Documents"},
	{"sheet", "Spreadsheets"}, {"slides", "Presentations"}, {"archive", "Archives"},
	{"audio", "Audio"}, {"video", "Video"}, {"other", "Other"},
}

// Status values. Only Identical means the bytes are proven to be the original.
const (
	Identical = "identical" // SHA-256 matches the deleted log
	Damaged   = "damaged"   // the inode is in the log, but the content differs (overwritten)
	Unknown   = "unknown"   // no log entry: nothing to compare with
)

// Item is one recovered file.
type Item struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	NameSource   string     `json:"nameSource"` // log | dirent | generated
	OriginalPath string     `json:"originalPath"`
	Type         string     `json:"type"`
	Format       string     `json:"format"`
	Ext          string     `json:"ext"`
	Size         int64      `json:"size"`
	SHA256       string     `json:"sha256"`
	Method       string     `json:"method"` // inode | journal | carve
	Inode        uint32     `json:"inode"`
	DeletedAt    *time.Time `json:"deletedAt"`
	Status       string     `json:"status"`
	LiveCopyAt   *string    `json:"liveCopyAt"`
	Restored     bool       `json:"restored"`

	Evidence *Evidence `json:"evidence,omitempty"`

	host      string // the recovered file in the scan folder
	uploadSHA string // the hash in the deleted log entry it matched, if any
}

// Result is the recovered files of one scan.
type Result struct {
	ScanID     string `json:"scanId"`
	Generation uint64 `json:"generation"`
	TookMs     int64  `json:"tookMs"`
	Deep       bool   `json:"deep"`
	FS         FSInfo `json:"fs"`
	Items      []Item `json:"items"`
}

// FSInfo is what the scan read from the ext4 superblock.
type FSInfo struct {
	BlockSize    uint32 `json:"blockSize"`
	Blocks       uint64 `json:"blocks"`
	Inodes       uint32 `json:"inodes"`
	InodeSize    uint16 `json:"inodeSize"`
	Groups       uint32 `json:"groups"`
	JournalInode uint32 `json:"journalInode"`
}

// TypeCount is a dropdown entry with the number of items it would show.
type TypeCount struct {
	TypeDef
	Count int `json:"count"`
}

// Recovery runs scans in the background and keeps one finished scan per
// (generation, deep) for one FS.
type Recovery struct {
	fs    *vfs.FS        // names, hashes and dates to compare with, and where restored files go
	src   storage.Source // what is scanned
	mu    sync.Mutex     // guards scans and the scan folders of finished scans
	scans map[string]*scan

	layoutMu sync.Mutex // guards layout
	layout   *layout
}

// New returns a Recovery that scans src, the disk of fs. The caller closes src after it.
func New(fs *vfs.FS, src storage.Source) *Recovery {
	return &Recovery{fs: fs, src: src, scans: map[string]*scan{}}
}

// device reads the filesystem of the source. Call it under the disk mutex.
func (r *Recovery) device() (*ext4.Device, error) {
	rd, size, err := r.src.ReaderAt()
	if err != nil {
		return nil, err
	}
	return ext4.New(rd, size)
}

// Close cancels running scans and removes every scan folder.
func (r *Recovery) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, s := range r.scans {
		s.cancel()
		<-s.done
		os.RemoveAll(s.dir)
		delete(r.scans, id)
	}
}

// ValidType reports whether key is one of Types.
func ValidType(key string) bool {
	for _, t := range Types {
		if t.Key == key {
			return true
		}
	}
	return false
}

func visible(it Item, typ string, showExisting bool) bool {
	if typ != "all" && it.Type != typ {
		return false
	}
	return showExisting || (it.LiveCopyAt == nil && !it.Restored)
}

// get returns a scan by id. Unknown ids are scans that were dropped because
// the disk changed (or the server restarted), so they are stale.
func (r *Recovery) get(id string) (*scan, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.scans[id]
	if s == nil {
		return nil, fmt.Errorf("%w: scan %s", ErrStaleScan, id)
	}
	return s, nil
}

// Recording returns the events of a scan.
func (r *Recovery) Recording(id string) (*Recording, error) {
	s, err := r.get(id)
	if err != nil {
		return nil, err
	}
	return s.rec, nil
}

// Cancel stops a running scan. A finished one stays as it is.
func (r *Recovery) Cancel(id string) error {
	s, err := r.get(id)
	if err != nil {
		return err
	}
	s.cancel()
	return nil
}

// Results waits for a scan to end and returns its files of type typ (a Types
// key), most recently deleted first. Files that still exist live or in the
// Trash, and files already restored, are left out unless showExisting.
func (r *Recovery) Results(ctx context.Context, id, typ string, showExisting bool) (Result, error) {
	if !ValidType(typ) {
		return Result{}, fmt.Errorf("%w: %q", ErrUnknownType, typ)
	}
	s, err := r.get(id)
	if err != nil {
		return Result{}, err
	}
	select {
	case <-s.done:
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
	if s.err != nil {
		return Result{}, s.err
	}
	if s.gen != r.fs.Generation() {
		return Result{}, ErrStaleScan
	}
	res := Result{ScanID: s.id, Generation: s.gen, TookMs: s.end.ElapsedMs, Deep: s.deep, FS: s.fs, Items: []Item{}}
	for _, it := range s.items {
		if visible(it, typ, showExisting) {
			res.Items = append(res.Items, it)
		}
	}
	return res, nil
}

// Scan is Start and Results in one call.
func (r *Recovery) Scan(typ string, deep, showExisting bool) (Result, error) {
	if !ValidType(typ) {
		return Result{}, fmt.Errorf("%w: %q", ErrUnknownType, typ)
	}
	id, _ := r.Start(deep)
	return r.Results(context.Background(), id, typ, showExisting)
}

// TypeCounts returns the dropdown with counts (running or reusing the scan).
func (r *Recovery) TypeCounts(deep, showExisting bool) ([]TypeCount, error) {
	res, err := r.Scan("all", deep, showExisting)
	if err != nil {
		return nil, err
	}
	out := make([]TypeCount, len(Types))
	for i, t := range Types {
		out[i].TypeDef = t
		for _, it := range res.Items {
			if visible(it, t.Key, showExisting) {
				out[i].Count++
			}
		}
	}
	return out, nil
}

// lookup finds items of a current scan. It holds r.mu so the scan folder is
// not removed while the caller (fn) reads the files.
func (r *Recovery) lookup(scanID string, ids []string, fn func([]Item) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.scans[scanID]
	if s == nil || !s.finished() {
		return fmt.Errorf("%w: scan %s (scan again)", ErrStaleScan, scanID)
	}
	if s.err != nil {
		return s.err
	}
	if s.gen != r.fs.Generation() {
		return ErrStaleScan
	}
	items := make([]Item, 0, len(ids))
	for _, id := range ids {
		found := false
		for _, it := range s.items {
			if it.ID == id {
				items, found = append(items, it), true
				break
			}
		}
		if !found {
			return fmt.Errorf("%w: item %s in scan %s", ErrNotFound, id, scanID)
		}
	}
	return fn(items)
}

// Item returns one item of a current scan (for Properties).
func (r *Recovery) Item(scanID, id string) (it Item, err error) {
	err = r.lookup(scanID, []string{id}, func(items []Item) error { it = items[0]; return nil })
	return it, err
}

// Open opens the recovered file for preview or download. The caller closes it.
func (r *Recovery) Open(scanID, id string) (f *os.File, it Item, err error) {
	err = r.lookup(scanID, []string{id}, func(items []Item) error {
		it = items[0]
		f, err = os.Open(it.host)
		return err
	})
	return f, it, err
}

// copyOut copies items out of the scan folder into a new temp folder, so a
// rescan cannot remove them mid-write. The caller removes the folder.
func copyOut(items []Item) (dir string, hosts []string, err error) {
	if dir, err = os.MkdirTemp("", "recovery-lab-restore-"); err != nil {
		return "", nil, err
	}
	for i, it := range items {
		dst := filepath.Join(dir, fmt.Sprint(i))
		if err = copyFile(it.host, dst); err != nil {
			os.RemoveAll(dir)
			return "", nil, err
		}
		hosts = append(hosts, dst)
	}
	return dir, hosts, nil
}

// Restore writes items of a current scan into the image and returns their
// new paths. to is "original" (the original folder, recreated if missing;
// Home for items with no known location) or a folder path. A taken name
// becomes "name (recovered).ext". The generation is bumped once.
func (r *Recovery) Restore(scanID string, ids []string, to string) ([]string, error) {
	var items []Item
	var dir string
	var hosts []string
	err := r.lookup(scanID, ids, func(its []Item) (err error) {
		items = its
		dir, hosts, err = copyOut(its)
		return err
	})
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	imp := make([]vfs.ImportItem, len(items))
	for i, it := range items {
		d := to
		if to == "original" {
			d = "/"
			if it.OriginalPath != "" {
				d = path.Dir(it.OriginalPath)
			}
		}
		imp[i] = vfs.ImportItem{HostPath: hosts[i], Dir: d, Name: it.Name}
	}
	return r.fs.Import(imp)
}

// Sources turns recovered items into vfs paste sources, so Ctrl+V and drops
// of recovered files go through vfs.Paste like any other paste. The files
// are copied out of the scan folder first; call cleanup after the paste.
func (r *Recovery) Sources(scanID string, ids []string) (srcs []vfs.Source, cleanup func(), err error) {
	var dir string
	err = r.lookup(scanID, ids, func(its []Item) error {
		var hosts []string
		var err error
		if dir, hosts, err = copyOut(its); err != nil {
			return err
		}
		for i, it := range its {
			srcs = append(srcs, vfs.Source{Kind: vfs.KindHost, HostPath: hosts[i], Name: it.Name})
		}
		return nil
	})
	if err != nil {
		return nil, func() {}, err
	}
	return srcs, func() { os.RemoveAll(dir) }, nil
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

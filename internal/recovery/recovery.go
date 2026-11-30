// Package recovery runs the forensic scanner on the web app's disk and turns
// its results into Recover-page items: typed for the dropdown, named from the
// deleted log, ordered most recently deleted first, and honestly labelled
// identical, damaged or unknown.
//
// Recovered files are written to a host folder under os.TempDir(), never
// into the image, until the user restores or pastes them.
package recovery

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sync"
	"time"

	"recovery-lab/internal/ext4"
	"recovery-lab/internal/report"
	"recovery-lab/internal/scanner"
	"recovery-lab/internal/vfs"
)

// Errors.
var (
	ErrStaleScan   = errors.New("the disk changed since this scan; scan again")
	ErrUnknownType = errors.New("unknown file type")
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

	host string // the recovered file in the scan folder
}

// Result is what one Scan call returns.
type Result struct {
	ScanID     string `json:"scanId"`
	Generation uint64 `json:"generation"`
	TookMs     int64  `json:"tookMs"`
	Deep       bool   `json:"deep"`
	// Cached is true when the results come from an earlier pass over the same
	// disk state (same generation), not from a pass run for this call.
	Cached bool   `json:"cached"`
	FS     FSInfo `json:"fs"`
	Items  []Item `json:"items"`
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

type scan struct {
	id     string
	gen    uint64
	deep   bool
	tookMs int64
	fs     FSInfo
	dir    string
	items  []Item
}

// Recovery caches one scan per (generation, deep) for one FS.
type Recovery struct {
	fs    *vfs.FS
	mu    sync.Mutex // guards scans; taken before the vfs mutex, never after
	scans map[string]*scan
}

// New returns a Recovery for fs.
func New(fs *vfs.FS) *Recovery {
	return &Recovery{fs: fs, scans: map[string]*scan{}}
}

// Close removes every scan folder.
func (r *Recovery) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, s := range r.scans {
		os.RemoveAll(s.dir)
		delete(r.scans, id)
	}
}

func validType(key string) bool {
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

// Scan returns the recovered files of type typ (a Types key), most recently
// deleted first. The scan itself runs once per generation and deep flag; the
// type only filters the cached results. Files that still exist live or in
// the Trash, and files already restored, are left out unless showExisting.
func (r *Recovery) Scan(typ string, deep, showExisting bool) (Result, error) {
	if !validType(typ) {
		return Result{}, fmt.Errorf("%w: %q", ErrUnknownType, typ)
	}
	s, fresh, err := r.get(deep)
	if err != nil {
		return Result{}, err
	}
	res := Result{ScanID: s.id, Generation: s.gen, TookMs: s.tookMs, Deep: s.deep, Cached: !fresh, FS: s.fs, Items: []Item{}}
	for _, it := range s.items {
		if visible(it, typ, showExisting) {
			res.Items = append(res.Items, it)
		}
	}
	return res, nil
}

// TypeCounts returns the dropdown with counts (running or reusing the scan).
func (r *Recovery) TypeCounts(deep, showExisting bool) ([]TypeCount, error) {
	s, _, err := r.get(deep)
	if err != nil {
		return nil, err
	}
	out := make([]TypeCount, len(Types))
	for i, t := range Types {
		out[i].TypeDef = t
		for _, it := range s.items {
			if visible(it, t.Key, showExisting) {
				out[i].Count++
			}
		}
	}
	return out, nil
}

// get returns the cached scan for the current generation, or runs one.
// Scans of older generations are dropped and their folders removed.
func (r *Recovery) get(deep bool) (s *scan, fresh bool, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	gen := r.fs.Generation()
	for id, s := range r.scans {
		switch {
		case s.gen == gen && s.deep == deep:
			return s, false, nil
		case s.gen != gen:
			os.RemoveAll(s.dir)
			delete(r.scans, id)
		}
	}
	if s, err = r.run(deep); err != nil {
		return nil, false, err
	}
	r.scans[s.id] = s
	return s, true, nil
}

// run scans the image under the vfs mutex: inode + journal passes, plus
// carving when deep.
func (r *Recovery) run(deep bool) (*scan, error) {
	start := time.Now()
	s := &scan{id: "s_" + randHex(6), deep: deep}
	var results []report.Result
	var blockSize uint64
	err := r.fs.WithLock(func(img string, gen uint64) error {
		s.gen = gen
		dir, err := os.MkdirTemp("", fmt.Sprintf("recovery-lab-scan-%d-%v-", gen, deep))
		if err != nil {
			return err
		}
		s.dir = dir
		dev, err := ext4.Open(img)
		if err != nil {
			return err
		}
		defer dev.Close()
		blockSize = uint64(dev.SB.BlockSize)
		sb := dev.SB
		s.fs = FSInfo{BlockSize: sb.BlockSize, Blocks: sb.BlocksCount, Inodes: sb.InodesCount, InodeSize: sb.InodeSize,
			Groups: sb.GroupCount, JournalInode: sb.JournalInum}
		sc, err := scanner.New(dev, scanner.Options{OutDir: dir, DoInode: true, DoJournal: true, DoCarve: deep})
		if err != nil {
			return err
		}
		results, err = sc.Run()
		return err
	})
	if err == nil {
		var live map[string]string
		if live, err = r.fs.Hashes(); err == nil {
			s.items = buildItems(results, r.fs.DeletedLog(), live, r.fs.Restored(), blockSize)
		}
	}
	if err != nil {
		if s.dir != "" {
			os.RemoveAll(s.dir)
		}
		return nil, err
	}
	s.tookMs = time.Since(start).Milliseconds()
	return s, nil
}

// lookup finds items of a current scan. It holds r.mu so the scan folder is
// not removed while the caller (fn) reads the files.
func (r *Recovery) lookup(scanID string, ids []string, fn func([]Item) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.scans[scanID]
	if s == nil {
		return fmt.Errorf("%w: scan %s (scan again)", ErrStaleScan, scanID)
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

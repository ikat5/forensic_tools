package recovery

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"

	"recovery-lab/internal/report"
	"recovery-lab/internal/vfs"
)

// matcher names, dates and labels scanner results by comparing them with the
// deleted log and the files that still exist.
type matcher struct {
	bySHA     map[string]vfs.DeletedEntry
	byIno     map[uint32]vfs.DeletedEntry
	live      map[string]string
	restored  map[string]bool
	blockSize uint64
}

func newMatcher(log []vfs.DeletedEntry, live map[string]string, restored map[string]bool, blockSize uint64) *matcher {
	m := &matcher{bySHA: map[string]vfs.DeletedEntry{}, byIno: map[uint32]vfs.DeletedEntry{},
		live: live, restored: restored, blockSize: blockSize}
	for _, e := range log { // oldest first, so the newest entry wins
		m.bySHA[e.SHA256] = e
		m.byIno[e.Inode] = e
	}
	return m
}

// item turns one scanner result into an item without an ID.
//
//   - log match by SHA-256 → Identical, named and dated from the log;
//   - else log match by inode → Damaged (the blocks were reused);
//   - else Unknown, named from directory slack, or recovered_<inode> / carved_<offset>.
func (m *matcher) item(x report.Result) Item {
	it := Item{Format: x.Format, Size: int64(x.Size), SHA256: x.SHA256, Method: methodKey(x.Method),
		Inode: x.Inode, Status: Unknown, host: x.OutPath, Restored: m.restored[x.SHA256]}
	e, ok := m.bySHA[x.SHA256]
	if ok {
		it.Status = Identical
	} else if x.Inode != 0 {
		if e, ok = m.byIno[x.Inode]; ok {
			it.Status = Damaged
		}
	}
	switch {
	case ok:
		t := e.DeletedAt
		it.DeletedAt, it.OriginalPath, it.uploadSHA = &t, e.OriginalPath, e.SHA256
		it.Name, it.NameSource = path.Base(e.OriginalPath), "log"
	case x.Name != "":
		it.Name, it.NameSource = vfs.Sanitize(x.Name), "dirent"
	}
	it.Type, it.Ext = classify(x, it.Name)
	if it.Name == "" {
		it.NameSource = "generated"
		if x.Inode != 0 {
			it.Name = fmt.Sprintf("recovered_%d.%s", x.Inode, it.Ext)
		} else {
			it.Name = fmt.Sprintf("carved_%d.%s", x.FirstBlk*m.blockSize, it.Ext)
		}
	}
	if loc, ok := m.live[x.SHA256]; ok {
		it.LiveCopyAt = &loc
	}
	return it
}

// sortItems puts the most recently deleted first (items without a log entry
// last) and numbers them in that order.
func sortItems(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i].DeletedAt, items[j].DeletedAt
		switch {
		case a != nil && b != nil && !a.Equal(*b):
			return a.After(*b)
		case (a == nil) != (b == nil):
			return a != nil
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})
	for i := range items {
		items[i].ID = fmt.Sprint(i + 1)
	}
}

func methodKey(m report.Method) string {
	switch m {
	case report.MethodInode:
		return "inode"
	case report.MethodJournal:
		return "journal"
	}
	return "carve"
}

// classify returns the dropdown type and the extension of a recovered file.
// Zip containers are opened: the engine reports every PK file as OOXML/docx,
// so word/, xl/, ppt/ (or an ODF mimetype) decide the type. Otherwise a known
// name's extension wins over the engine's guess.
func classify(x report.Result, name string) (typ, ext string) {
	nameExt := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	if isZip(x.OutPath) {
		typ, ext = zipKind(x.OutPath)
		if nameExt != "" {
			ext = nameExt
		}
		return typ, ext
	}
	if nameExt != "" {
		return vfs.TypeOf(name, false), nameExt
	}
	return vfs.TypeOf("x."+x.Ext, false), x.Ext
}

func isZip(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, 4)
	_, err = io.ReadFull(f, b)
	return err == nil && bytes.Equal(b, []byte("PK\x03\x04"))
}

// zipKind looks inside a zip. A zip that cannot be read (damaged) is an archive.
func zipKind(p string) (typ, ext string) {
	z, err := zip.OpenReader(p)
	if err != nil {
		return "archive", "zip"
	}
	defer z.Close()
	for _, f := range z.File {
		switch {
		case strings.HasPrefix(f.Name, "word/"):
			return "document", "docx"
		case strings.HasPrefix(f.Name, "xl/"):
			return "sheet", "xlsx"
		case strings.HasPrefix(f.Name, "ppt/"):
			return "slides", "pptx"
		case f.Name == "mimetype":
			if t, e := odfKind(f); t != "" {
				return t, e
			}
		}
	}
	return "archive", "zip"
}

func odfKind(f *zip.File) (typ, ext string) {
	rc, err := f.Open()
	if err != nil {
		return "", ""
	}
	defer rc.Close()
	b, _ := io.ReadAll(io.LimitReader(rc, 128))
	switch strings.TrimSpace(string(b)) {
	case "application/vnd.oasis.opendocument.text":
		return "document", "odt"
	case "application/vnd.oasis.opendocument.spreadsheet":
		return "sheet", "ods"
	case "application/vnd.oasis.opendocument.presentation":
		return "slides", "odp"
	}
	return "", ""
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

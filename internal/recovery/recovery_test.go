package recovery

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path"
	"path/filepath"
	"testing"
	"time"

	"recovery-lab/internal/disk"
	"recovery-lab/internal/report"
	"recovery-lab/internal/storage"
	"recovery-lab/internal/vfs"
)

func newFS(t *testing.T) *vfs.FS {
	t.Helper()
	if !disk.Available() {
		t.Skip("debugfs/mke2fs not installed")
	}
	tmp := t.TempDir()
	skel := filepath.Join(tmp, "skel")
	for _, d := range []string{"Desktop", "Documents", "Downloads", "Music", "Pictures"} {
		if err := os.MkdirAll(filepath.Join(skel, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	img := filepath.Join(tmp, "web.img")
	if err := disk.Create(img, 32, skel); err != nil {
		t.Fatal(err)
	}
	f, err := vfs.Open(img, filepath.Join(tmp, "web-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func newRecovery(t *testing.T, f *vfs.FS) *Recovery {
	src := storage.NewImageSource(f.Image())
	t.Cleanup(func() { src.Close() })
	return New(f, src)
}

// must returns v, or panics (failing the test) on err.
func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func random(n int) []byte { b := make([]byte, n); rand.Read(b); return b }

func shaOf(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func cat(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

// ooxml builds a real zip with the given member, like a docx/xlsx/pptx.
func ooxml(t *testing.T, member string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, name := range []string{"[Content_Types].xml", member} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte("<xml>" + hex.EncodeToString(random(2000)) + "</xml>"))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// read dumps an image file.
func read(t *testing.T, f *vfs.FS, p string) []byte {
	t.Helper()
	host := filepath.Join(t.TempDir(), "out")
	if err := disk.Dump(f.Image(), p, host); err != nil {
		t.Fatalf("Dump %s: %v", p, err)
	}
	return must(os.ReadFile(host))
}

type file struct {
	path string
	data []byte
}

// uploadAll uploads files in order (the order decides inode numbers).
func uploadAll(t *testing.T, f *vfs.FS, files []file) []string {
	t.Helper()
	var paths []string
	for _, x := range files {
		paths = append(paths, must(f.Upload(path.Dir(x.path), path.Base(x.path), bytes.NewReader(x.data))))
	}
	return paths
}

// TestRecoverByType is the Phase 3 check: upload jpg + pdf + docx + xlsx +
// mp3 + bin → trash → empty → type image → only the jpg → restore → bytes match.
//
// Every write after a delete can reuse a deleted file's inode and blocks
// (debugfs takes the lowest free one), so everything is recovered from the
// first scan: copies are taken out of the scan folder before writing.
func TestRecoverByType(t *testing.T) {
	f := newFS(t)
	files := []file{
		{"/Pictures/photo.jpg", cat([]byte{0xFF, 0xD8, 0xFF, 0xE0}, random(40000), []byte{0xFF, 0xD9})},
		{"/Documents/report.pdf", cat([]byte("%PDF-1.4\n"), random(20000), []byte("\n%%EOF\n"))},
		{"/Documents/letter.docx", ooxml(t, "word/document.xml")},
		{"/Documents/budget.xlsx", ooxml(t, "xl/workbook.xml")},
		{"/Music/song.mp3", cat([]byte("ID3\x03\x00\x00\x00\x00\x00\x00"), random(30000))},
		{"/Downloads/blob.bin", cat([]byte{0, 1, 2, 3}, random(10000))},
	}
	byName := map[string][]byte{}
	for _, x := range files {
		byName[path.Base(x.path)] = x.data
	}
	must(f.Trash(uploadAll(t, f, files)))
	if err := f.EmptyTrash(); err != nil {
		t.Fatal(err)
	}
	if err := f.Delete([]string{"/Music"}); err != nil { // the original folder of song.mp3 is gone too
		t.Fatal(err)
	}

	r := newRecovery(t, f)
	defer r.Close()

	counts := map[string]int{}
	for _, c := range must(r.TypeCounts(false, false)) {
		counts[c.Key] = c.Count
	}
	want := map[string]int{"all": 6, "image": 1, "pdf": 1, "document": 1, "sheet": 1, "slides": 0,
		"archive": 0, "audio": 1, "video": 0, "other": 1}
	for k, n := range want {
		if counts[k] != n {
			t.Errorf("count[%s] = %d, want %d (all counts %v)", k, counts[k], n, counts)
		}
	}

	res := must(r.Scan("image", false, false))
	if len(res.Items) != 1 {
		t.Fatalf("image scan: %d items, want only the jpg: %+v", len(res.Items), res.Items)
	}
	jpg := res.Items[0]
	if jpg.Name != "photo.jpg" || jpg.NameSource != "log" || jpg.OriginalPath != "/Pictures/photo.jpg" ||
		jpg.Status != Identical || jpg.Method != "inode" || jpg.DeletedAt == nil ||
		jpg.SHA256 != shaOf(byName["photo.jpg"]) || jpg.Type != "image" || jpg.LiveCopyAt != nil {
		t.Fatalf("jpg item = %+v", jpg)
	}

	// docx and xlsx are both PK zips: sorted by what is inside
	ids := map[string]string{}
	for typ, name := range map[string]string{"pdf": "report.pdf", "document": "letter.docx", "sheet": "budget.xlsx",
		"audio": "song.mp3", "other": "blob.bin"} {
		got := must(r.Scan(typ, false, false))
		if len(got.Items) != 1 || got.Items[0].Name != name || got.Items[0].Status != Identical {
			t.Fatalf("Scan(%s) = %+v, want only %s", typ, got.Items, name)
		}
		if got.ScanID != res.ScanID {
			t.Errorf("Scan(%s) rescanned: switching type must reuse the cached scan", typ)
		}
		ids[name] = got.Items[0].ID
	}
	if _, err := r.Scan("bogus", false, false); !errors.Is(err, ErrUnknownType) {
		t.Fatalf("bad type = %v", err)
	}

	// preview / properties
	fh, it, err := r.Open(res.ScanID, ids["letter.docx"])
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := readAll(fh); it.Name != "letter.docx" || !bytes.Equal(data, byName["letter.docx"]) {
		t.Fatalf("Open = %s", it.Name)
	}
	if _, err := r.Item(res.ScanID, "999"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing item = %v", err)
	}

	// Ctrl+C in Recover: copied out now, pasted after the restore below
	srcs, cleanup, err := r.Sources(res.ScanID, []string{ids["report.pdf"]})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	// restore to the original locations: bytes match; /Music is recreated
	oldDir := r.scans[res.ScanID].dir
	back := must(r.Restore(res.ScanID, []string{jpg.ID, ids["song.mp3"]}, "original"))
	if back[0] != "/Pictures/photo.jpg" || back[1] != "/Music/song.mp3" {
		t.Fatalf("restore = %v", back)
	}
	for _, p := range back {
		if !bytes.Equal(read(t, f, p), byName[path.Base(p)]) {
			t.Fatalf("restored %s: bytes differ", p)
		}
	}

	// Ctrl+V into Desktop goes through vfs.Paste
	pr := must(f.Paste("/Desktop", false, srcs, vfs.Ask))
	if pr.Done[0].Path != "/Desktop/report.pdf" || !bytes.Equal(read(t, f, "/Desktop/report.pdf"), byName["report.pdf"]) {
		t.Fatalf("paste recovered: %+v", pr)
	}

	// the writes bumped the generation: the old scan is stale and its folder goes
	if _, err := r.Restore(res.ScanID, []string{jpg.ID}, "original"); !errors.Is(err, ErrStaleScan) {
		t.Fatalf("restore from stale scan = %v, want ErrStaleScan", err)
	}
	again := must(r.Scan("image", false, false))
	if again.ScanID == res.ScanID || len(again.Items) != 0 {
		t.Fatalf("after restore: %+v (the restored jpg must not show again)", again.Items)
	}
	if id, cached := r.Start(false); id != again.ScanID || !cached {
		t.Fatalf("Start = %s, %v, want the finished scan %s", id, cached, again.ScanID)
	}
	if again.FS.Inodes == 0 || again.FS.BlockSize == 0 || again.FS.Groups == 0 {
		t.Fatalf("fs = %+v", again.FS)
	}
	if _, err := os.Stat(oldDir); !os.IsNotExist(err) {
		t.Fatalf("old scan folder not removed: %v", err)
	}

	dir := r.scans[again.ScanID].dir
	r.Close()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("Close must remove scan folders")
	}
}

// TestLiveCopiesAndNames: a deleted file whose content still exists is hidden
// unless showExisting; restoring onto a taken name gives "(recovered)".
// Nothing is written between the deletes and the scan.
func TestLiveCopiesAndNames(t *testing.T) {
	f := newFS(t)
	keep := cat([]byte("\x89PNG\r\n\x1a\n"), random(5000))
	p, q := cat([]byte("\x89PNG\r\n\x1a\n"), random(6000)), cat([]byte("\x89PNG\r\n\x1a\n"), random(7000))
	uploadAll(t, f, []file{{"/Desktop/keep.png", keep}, {"/Documents/keep.png", keep},
		{"/Pictures/a.png", p}, {"/Pictures/b.png", q}})
	if err := f.Delete([]string{"/Desktop/keep.png", "/Pictures/a.png"}); err != nil {
		t.Fatal(err)
	}
	must(f.Rename("/Pictures/b.png", "a.png")) // a live a.png now holds other content

	r := newRecovery(t, f)
	defer r.Close()
	hidden := must(r.Scan("image", false, false))
	if len(hidden.Items) != 1 || hidden.Items[0].Name != "a.png" {
		t.Fatalf("default scan: %+v (keep.png has a live copy and must be hidden)", hidden.Items)
	}
	all := must(r.Scan("image", false, true))
	if len(all.Items) != 2 {
		t.Fatalf("showExisting: %+v", all.Items)
	}
	var keepID, aID string
	for _, it := range all.Items {
		switch it.Name {
		case "keep.png":
			keepID = it.ID
			if it.LiveCopyAt == nil || *it.LiveCopyAt != "/Documents/keep.png" || it.Status != Identical {
				t.Fatalf("keep.png = %+v", it)
			}
		case "a.png":
			aID = it.ID
		}
	}
	back := must(r.Restore(all.ScanID, []string{aID, keepID}, "original"))
	if back[0] != "/Pictures/a (recovered).png" || back[1] != "/Desktop/keep.png" {
		t.Fatalf("restore = %v", back)
	}
	if !bytes.Equal(read(t, f, back[0]), p) || !bytes.Equal(read(t, f, "/Pictures/a.png"), q) {
		t.Fatal("restore must not touch the live a.png")
	}
	if !f.Restored()[shaOf(p)] {
		t.Fatal("restored hash not recorded")
	}
}

func readAll(fh *os.File) ([]byte, error) {
	defer fh.Close()
	var b bytes.Buffer
	_, err := b.ReadFrom(fh)
	return b.Bytes(), err
}

func TestItems(t *testing.T) {
	t1 := time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	log := []vfs.DeletedEntry{
		{Inode: 12, OriginalPath: "/Pictures/old.jpg", SHA256: "aaa", DeletedAt: t1},
		{Inode: 13, OriginalPath: "/Documents/over.pdf", SHA256: "xxx", DeletedAt: t2},
	}
	results := []report.Result{
		{Method: report.MethodInode, Inode: 12, SHA256: "aaa", Ext: "jpg", Name: "slack-name.jpg"},
		{Method: report.MethodInode, Inode: 13, SHA256: "bbb", Ext: "pdf"},
		{Method: report.MethodJournal, Inode: 14, SHA256: "ccc", Ext: "png", Name: `bad"name.png`},
		{Method: report.MethodInode, Inode: 15, SHA256: "ddd", Ext: "mp4"},
		{Method: report.MethodCarve, FirstBlk: 10, SHA256: "eee", Ext: "pdf"},
		{Method: report.MethodInode, Inode: 16, SHA256: "fff", Ext: "bin"},
	}
	live := map[string]string{"fff": "/Downloads/still-here.bin"}
	m := newMatcher(log, live, map[string]bool{"ddd": true}, 4096)
	var items []Item
	for _, x := range results {
		items = append(items, m.item(x))
	}
	sortItems(items)

	type row struct{ id, name, src, status, method, typ string }
	want := []row{
		{"1", "over.pdf", "log", Damaged, "inode", "pdf"},            // newest deletion first
		{"2", "old.jpg", "log", Identical, "inode", "image"},         // log name beats slack name
		{"3", "bad_name.png", "dirent", Unknown, "journal", "image"}, // no log: last, A-Z
		{"4", "carved_40960.pdf", "generated", Unknown, "carve", "pdf"},
		{"5", "recovered_15.mp4", "generated", Unknown, "inode", "video"},
		{"6", "recovered_16.bin", "generated", Unknown, "inode", "other"},
	}
	if len(items) != len(want) {
		t.Fatalf("%d items", len(items))
	}
	for i, w := range want {
		it := items[i]
		got := row{it.ID, it.Name, it.NameSource, it.Status, it.Method, it.Type}
		if got != w {
			t.Errorf("item %d = %+v, want %+v", i, got, w)
		}
	}
	if items[0].DeletedAt == nil || !items[0].DeletedAt.Equal(t2) || items[0].OriginalPath != "/Documents/over.pdf" {
		t.Errorf("damaged item keeps the log's time and path: %+v", items[0])
	}
	if items[2].DeletedAt != nil {
		t.Error("items with no log entry have no deletedAt")
	}

	// hiding: live copies and restored files only with showExisting
	if items[5].LiveCopyAt == nil || visible(items[5], "all", false) || !visible(items[5], "all", true) {
		t.Errorf("live copy: %+v", items[5])
	}
	if !items[4].Restored || visible(items[4], "video", false) || !visible(items[4], "video", true) {
		t.Errorf("restored: %+v", items[4])
	}
	if visible(items[1], "pdf", true) || !visible(items[1], "image", true) {
		t.Error("type filter")
	}
}

func TestZipKind(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	odt := func(mime string) []byte {
		var buf bytes.Buffer
		z := zip.NewWriter(&buf)
		w, _ := z.Create("mimetype")
		w.Write([]byte(mime))
		z.Create("content.xml")
		z.Close()
		return buf.Bytes()
	}
	cases := []struct {
		file, name      string
		data            []byte
		engineExt       string
		wantTyp, wantEx string
	}{
		{"1", "", ooxml(t, "word/document.xml"), "docx", "document", "docx"},
		{"2", "", ooxml(t, "xl/workbook.xml"), "docx", "sheet", "xlsx"},
		{"3", "", ooxml(t, "ppt/presentation.xml"), "docx", "slides", "pptx"},
		{"4", "", ooxml(t, "photos/a.jpg"), "docx", "archive", "zip"}, // engine says docx for every PK file
		{"5", "", odt("application/vnd.oasis.opendocument.spreadsheet"), "docx", "sheet", "ods"},
		{"6", "", odt("application/vnd.oasis.opendocument.text"), "docx", "document", "odt"},
		{"7", "", []byte("PK\x03\x04 truncated, damaged zip"), "docx", "archive", "zip"},
		{"8", "budget.xlsx", ooxml(t, "xl/workbook.xml"), "xlsx", "sheet", "xlsx"},
		{"9", "notes.txt", []byte("plain text"), "txt", "document", "txt"},
		{"10", "", []byte("plain text"), "go", "other", "go"},
	}
	for _, c := range cases {
		typ, ext := classify(report.Result{OutPath: write(c.file, c.data), Ext: c.engineExt}, c.name)
		if typ != c.wantTyp || ext != c.wantEx {
			t.Errorf("case %s: classify = %s/%s, want %s/%s", c.file, typ, ext, c.wantTyp, c.wantEx)
		}
	}
}

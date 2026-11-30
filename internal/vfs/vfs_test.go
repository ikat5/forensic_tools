package vfs

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"recovery-lab/internal/disk"
)

// newFS makes a fresh 32 MB image with an Ubuntu-like home and opens it.
func newFS(t *testing.T) (*FS, string) {
	t.Helper()
	if !disk.Available() {
		t.Skip("debugfs/mke2fs not installed")
	}
	tmp := t.TempDir()
	skel := filepath.Join(tmp, "skel")
	for _, d := range []string{"Desktop", "Documents", "Music", "Pictures"} {
		if err := os.MkdirAll(filepath.Join(skel, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	img := filepath.Join(tmp, "web.img")
	if err := disk.Create(img, 32, skel); err != nil {
		t.Fatal(err)
	}
	f, err := Open(img, filepath.Join(tmp, "web-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	return f, tmp
}

// must returns v, or panics (failing the test with a stack trace) on err.
// It cannot take t: Go only spreads a multi-value call when it is the sole argument.
func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func upload(t *testing.T, f *FS, dir, name, content string) string {
	t.Helper()
	return must(f.Upload(dir, name, strings.NewReader(content)))
}

func sum(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// read dumps an image file and returns its content.
func read(t *testing.T, f *FS, p string) string {
	t.Helper()
	host := filepath.Join(t.TempDir(), "out")
	if err := disk.Dump(f.img, p, host); err != nil {
		t.Fatalf("Dump %s: %v", p, err)
	}
	return string(must(os.ReadFile(host)))
}

// ls lists dir (dot-names included) as "a, b/, c" for compact assertions.
func ls(t *testing.T, f *FS, dir string) string {
	t.Helper()
	var out []string
	for _, e := range must(f.List(dir, true)) {
		n := e.Name
		if e.IsDir {
			n += "/"
		}
		out = append(out, n)
	}
	return strings.Join(out, ", ")
}

// raw lists dir straight from debugfs, internal names included.
func raw(t *testing.T, f *FS, dir string) string {
	t.Helper()
	var out []string
	for _, e := range must(disk.List(f.img, dir)) {
		out = append(out, e.Name)
	}
	return strings.Join(out, ", ")
}

func TestNamesAndPaths(t *testing.T) {
	for _, n := range []string{"My Photo (1).jpg", "Tom's notes, v2 & more @home #1+.txt", "Ünïcödé 写真.png"} {
		if err := ValidName(n); err != nil {
			t.Errorf("ValidName(%q) = %v", n, err)
		}
	}
	for _, n := range []string{"", "  ", ".hidden", "a/b", `a"b`, `a\b`, "a\nb", "a\x00", "a*b", strings.Repeat("x", 201)} {
		if err := ValidName(n); !errors.Is(err, ErrInvalidName) {
			t.Errorf("ValidName(%q) = %v, want ErrInvalidName", n, err)
		}
	}
	for in, want := range map[string]string{
		`evil"name\x.jpg`:   "evil_name_x.jpg",
		".bashrc":           "_bashrc",
		"a\nb.txt":          "a_b.txt",
		"":                  "Untitled",
		"***":               "___",
		"Pasted image 2026": "Pasted image 2026",
	} {
		if got := Sanitize(in); got != want || ValidName(got) != nil {
			t.Errorf("Sanitize(%q) = %q, want %q", in, got, want)
		}
	}
	if long := Sanitize(strings.Repeat("é", 150) + ".jpeg"); len(long) > MaxNameBytes || !strings.HasSuffix(long, ".jpeg") {
		t.Errorf("Sanitize(long) = %d bytes", len(long))
	}

	for in, want := range map[string]string{"/": "/", "/Documents/": "/Documents", "/a/.config/b c": "/a/.config/b c"} {
		if got, err := CleanPath(in); err != nil || got != want {
			t.Errorf("CleanPath(%q) = %q, %v", in, got, err)
		}
	}
	deep := strings.Repeat("/d", MaxDepth+1)
	for _, p := range []string{"", "Documents", "/a/../b", "/a/./b", "/a//b", "//", "/a\nb", `/a"b`, `/a\b`,
		"/Pictures/.trash-t_1", "/x/.vfs-1", deep} {
		if _, err := CleanPath(p); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("CleanPath(%q) = %v, want ErrInvalidPath", p, err)
		}
	}

	for _, c := range []struct {
		name, word string
		isDir      bool
		n          int
		want       string
	}{
		{"report.pdf", "copy", false, 1, "report (copy).pdf"},
		{"report.pdf", "copy", false, 2, "report (copy 2).pdf"},
		{"report (copy).pdf", "copy", false, 3, "report (copy 3).pdf"},
		{"v1.2 notes", "copy", true, 1, "v1.2 notes (copy)"},
		{"cat.jpg", "", false, 2, "cat (2).jpg"},
		{".bashrc", "", false, 2, ".bashrc (2)"},
		{"cat.jpg", "restored", false, 1, "cat (restored).jpg"},
	} {
		if got := numbered(c.name, c.isDir, c.word, c.n); got != c.want {
			t.Errorf("numbered(%q, %q, %d) = %q, want %q", c.name, c.word, c.n, got, c.want)
		}
	}
	for in, want := range map[string]string{"a.JPG": "image", "b.docx": "document", "c.xlsx": "sheet",
		"d.pptx": "slides", "e.zip": "archive", "f.mp3": "audio", "g.webm": "video", "h.pdf": "pdf", "i.bin": "other", "noext": "other"} {
		if got := TypeOf(in, false); got != want {
			t.Errorf("TypeOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBasicsAndGeneration(t *testing.T) {
	f, _ := newFS(t)
	if got := ls(t, f, "/"); got != "Desktop/, Documents/, Music/, Pictures/" {
		t.Fatalf("home = %q (lost+found must be hidden)", got)
	}
	g0 := f.Generation()
	must(f.Mkdir("/Documents", "Holiday 2026"))
	if f.Generation() != g0+1 {
		t.Fatalf("generation after Mkdir = %d, want %d", f.Generation(), g0+1)
	}
	if _, err := f.Mkdir("/Documents", "Holiday 2026"); !errors.Is(err, ErrExists) {
		t.Fatalf("Mkdir twice = %v, want ErrExists", err)
	}
	if _, err := f.Mkdir("/Documents", "bad\nname"); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("Mkdir bad name = %v", err)
	}
	g1 := f.Generation()
	must(f.List("/Documents", false))
	if _, err := f.Mkdir("/Nope", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Mkdir in missing folder = %v", err)
	}
	if f.Generation() != g1 {
		t.Fatal("reads and failed checks must not bump the generation")
	}

	// uploads: sanitized, auto-renamed, hashed
	p1 := upload(t, f, "/Pictures", `my "cat".jpg`, "meow")
	p2 := upload(t, f, "/Pictures", `my "cat".jpg`, "meow2")
	if p1 != "/Pictures/my _cat_.jpg" || p2 != "/Pictures/my _cat_ (2).jpg" {
		t.Fatalf("upload paths %q %q", p1, p2)
	}
	info := must(f.Info(p2))
	if info.SHA256 != sum("meow2") || info.Size != 5 || info.Type != "image" || info.Inode == 0 {
		t.Fatalf("Info = %+v", info)
	}

	// new empty documents
	d1 := must(f.NewFile("/Documents", "Untitled Document.txt"))
	d2 := must(f.NewFile("/Documents", "Untitled Document.txt"))
	if d2 != "/Documents/Untitled Document (2).txt" || must(f.Info(d1)).Size != 0 {
		t.Fatalf("NewFile = %q, %q", d1, d2)
	}

	// rename keeps the inode and the hash
	ino1 := must(f.Info(p1)).Inode
	np := must(f.Rename(p1, "cat.jpg"))
	if ri := must(f.Info(np)); np != "/Pictures/cat.jpg" || ri.Inode != ino1 || ri.SHA256 != sum("meow") {
		t.Fatalf("Rename = %q %+v", np, ri)
	}
	if _, err := f.Rename(np, "my _cat_ (2).jpg"); !errors.Is(err, ErrExists) {
		t.Fatalf("Rename onto existing = %v", err)
	}
	if _, err := f.Rename("/", "x"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("Rename Home = %v", err)
	}

	// dot-names only with showHidden
	if err := disk.Mkdir(f.img, "/", ".config"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ls(t, f, "/"), ".config") {
		t.Fatal("showHidden must list .config")
	}
	for _, e := range must(f.List("/", false)) {
		if e.Name == ".config" {
			t.Fatal(".config listed without showHidden")
		}
	}
}

func TestTrashFile(t *testing.T) {
	f, _ := newFS(t)
	p := upload(t, f, "/Pictures", "cat.jpg", "original")
	ino := must(f.Info(p)).Inode

	ids := must(f.Trash([]string{p}))
	if ls(t, f, "/Pictures") != "" {
		t.Fatal("trashed file still listed")
	}
	if got := raw(t, f, "/Pictures"); got != ".trash-"+ids[0] {
		t.Fatalf("raw /Pictures = %q", got)
	}
	tl := f.TrashList()
	if len(tl) != 1 || tl[0].OrigName != "cat.jpg" || tl[0].Dir != "/Pictures" || tl[0].Inode != ino || tl[0].Size != 8 {
		t.Fatalf("TrashList = %+v", tl)
	}

	upload(t, f, "/Pictures", "cat.jpg", "new one")
	back := must(f.Restore(ids, false))
	if back[0] != "/Pictures/cat (restored).jpg" || read(t, f, back[0]) != "original" {
		t.Fatalf("Restore = %v", back)
	}
	if must(f.Info(back[0])).Inode != ino || len(f.TrashList()) != 0 {
		t.Fatal("restore must keep the inode and empty the Trash")
	}
	if _, err := f.Restore(ids, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Restore twice = %v", err)
	}
}

func TestTrashFolderAndChild(t *testing.T) {
	f, _ := newFS(t)
	must(f.Mkdir("/Documents", "Trip"))
	a := upload(t, f, "/Documents/Trip", "a.txt", "A")
	upload(t, f, "/Documents/Trip", "b.txt", "B")

	// trash a child, then its folder
	childID := must(f.Trash([]string{a}))[0]
	dirID := must(f.Trash([]string{"/Documents/Trip"}))[0]
	if ls(t, f, "/Documents") != "" {
		t.Fatal("trashed folder still listed")
	}
	if _, err := f.Restore([]string{childID}, false); !errors.Is(err, ErrParentTrashed) {
		t.Fatalf("Restore child of trashed folder = %v, want ErrParentTrashed", err)
	}
	// "Restore the folder too?" → yes
	got := must(f.Restore([]string{childID}, true))
	if got[0] != "/Documents/Trip/a.txt" || ls(t, f, "/Documents/Trip") != "a.txt, b.txt" || read(t, f, got[0]) != "A" {
		t.Fatalf("Restore with parents = %v; Trip = %q", got, ls(t, f, "/Documents/Trip"))
	}
	if len(f.TrashList()) != 0 || f.trashByID(dirID) != nil {
		t.Fatal("both records must be gone")
	}

	// a folder restored under a new name takes its trashed child's Dir along
	childID = must(f.Trash([]string{"/Documents/Trip/a.txt"}))[0]
	dirID = must(f.Trash([]string{"/Documents/Trip"}))[0]
	must(f.Mkdir("/Documents", "Trip"))
	if got := must(f.Restore([]string{dirID}, false)); got[0] != "/Documents/Trip (restored)" {
		t.Fatalf("restore folder = %v", got)
	}
	if r := f.trashByID(childID); r.Dir != "/Documents/Trip (restored)" || r.PhysDir != r.Dir {
		t.Fatalf("child record = %+v", r)
	}
	if got := must(f.Restore([]string{childID}, false)); got[0] != "/Documents/Trip (restored)/a.txt" {
		t.Fatalf("restore child = %v", got)
	}

	// trashing a folder and its own child in one call works (deepest first)
	ids := must(f.Trash([]string{"/Documents/Trip (restored)", "/Documents/Trip (restored)/b.txt"}))
	if len(ids) != 2 || len(f.TrashList()) != 2 {
		t.Fatalf("Trash both = %v", ids)
	}
}

func TestPermanentDeleteAndLog(t *testing.T) {
	f, _ := newFS(t)
	p := upload(t, f, "/Pictures", "cat.jpg", "cat bytes")
	ino := must(f.Info(p)).Inode
	if err := f.Delete([]string{p}); err != nil {
		t.Fatal(err)
	}
	log := f.DeletedLog()
	if len(log) != 1 || log[0].Inode != ino || log[0].OriginalPath != p || log[0].SHA256 != sum("cat bytes") ||
		log[0].Size != 9 || log[0].Type != "image" || log[0].DeletedAt.IsZero() {
		t.Fatalf("log = %+v", log)
	}
	if _, ok := f.st.Files[inoKey(ino)]; ok {
		t.Fatal("meta of a deleted inode must be dropped")
	}

	// a file with no stored hash (seeded) is hashed before it is deleted
	host := filepath.Join(t.TempDir(), "seed.pdf")
	os.WriteFile(host, []byte("%PDF seed"), 0o644)
	must(disk.Write(f.img, host, "/Documents", "seed.pdf"))
	if err := f.Delete([]string{"/Documents/seed.pdf"}); err != nil {
		t.Fatal(err)
	}
	if l := f.DeletedLog(); l[1].SHA256 != sum("%PDF seed") || l[1].Type != "pdf" {
		t.Fatalf("seed log = %+v", l[1])
	}

	// Empty Trash: a folder with files and a separately trashed child, plus a file
	must(f.Mkdir("/Documents", "Old"))
	upload(t, f, "/Documents/Old", "x.txt", "X")
	upload(t, f, "/Documents/Old", "y.txt", "Y")
	must(f.Mkdir("/Documents/Old", "Sub"))
	upload(t, f, "/Documents/Old/Sub", "z.txt", "Z")
	must(f.Trash([]string{"/Documents/Old/y.txt"}))
	must(f.Trash([]string{"/Documents/Old"}))
	must(f.Trash([]string{upload(t, f, "/Music", "song.mp3", "la")}))
	if err := f.EmptyTrash(); err != nil {
		t.Fatal(err)
	}
	if len(f.TrashList()) != 0 || raw(t, f, "/Documents") != "" || raw(t, f, "/Music") != "" {
		t.Fatalf("after Empty: trash=%v docs=%q music=%q", f.TrashList(), raw(t, f, "/Documents"), raw(t, f, "/Music"))
	}
	got := map[string]string{}
	for _, e := range f.DeletedLog()[2:] {
		got[e.OriginalPath] = e.SHA256
	}
	want := map[string]string{"/Documents/Old/x.txt": sum("X"), "/Documents/Old/y.txt": sum("Y"),
		"/Documents/Old/Sub/z.txt": sum("Z"), "/Music/song.mp3": sum("la")}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("logged %v, want %v", got, want)
	}

	// Delete Permanently of one Trash item
	id := must(f.Trash([]string{upload(t, f, "/Pictures", "dog.jpg", "woof")}))[0]
	if err := f.DeleteTrash([]string{id}); err != nil || len(f.TrashList()) != 0 || raw(t, f, "/Pictures") != "" {
		t.Fatalf("DeleteTrash: %v", err)
	}
	if l := f.DeletedLog(); l[len(l)-1].OriginalPath != "/Pictures/dog.jpg" {
		t.Fatalf("last log = %+v", l[len(l)-1])
	}
}

func fsrc(paths ...string) []Source {
	var s []Source
	for _, p := range paths {
		s = append(s, Source{Kind: KindFS, Path: p})
	}
	return s
}

func TestPasteCopyCutConflicts(t *testing.T) {
	f, _ := newFS(t)
	a := upload(t, f, "/Pictures", "a.jpg", "AAA")
	b := upload(t, f, "/Pictures", "b.png", "BBB")
	c := upload(t, f, "/Pictures", "c.pdf", "CCC")

	// copy 3 files into another folder
	res := must(f.Paste("/Documents", false, fsrc(a, b, c), Ask))
	if len(res.Done) != 3 || ls(t, f, "/Documents") != "a.jpg, b.png, c.pdf" || ls(t, f, "/Pictures") != "a.jpg, b.png, c.pdf" {
		t.Fatalf("copy: %+v", res)
	}
	if must(f.Info("/Documents/a.jpg")).SHA256 != sum("AAA") || read(t, f, "/Documents/c.pdf") != "CCC" {
		t.Fatal("copy content differs")
	}

	// paste into the source's own folder → (copy), (copy 2); a copy of a copy → (copy 3)
	must(f.Paste("/Documents", false, fsrc("/Documents/a.jpg"), Ask))
	must(f.Paste("/Documents", false, fsrc("/Documents/a.jpg"), Ask))
	must(f.Paste("/Documents", false, fsrc("/Documents/a (copy).jpg"), Ask))
	if got := ls(t, f, "/Documents"); got != "a (copy 2).jpg, a (copy 3).jpg, a (copy).jpg, a.jpg, b.png, c.pdf" {
		t.Fatalf("copy names = %q", got)
	}

	// conflicts in another folder
	other := upload(t, f, "/Music", "a.jpg", "OTHER")
	res = must(f.Paste("/Documents", false, fsrc(other, "/Music"), Ask))
	if len(res.Conflicts) != 1 || res.Conflicts[0].Name != "a.jpg" || len(res.Done) != 1 || res.Done[0].Path != "/Documents/Music" {
		t.Fatalf("ask: %+v", res)
	}
	if read(t, f, "/Documents/a.jpg") != "AAA" {
		t.Fatal("Ask must not overwrite")
	}
	g := f.Generation()
	res = must(f.Paste("/Documents", false, fsrc(other), Skip))
	if len(res.Skipped) != 1 || f.Generation() != g || read(t, f, "/Documents/a.jpg") != "AAA" {
		t.Fatalf("skip: %+v", res)
	}
	res = must(f.Paste("/Documents", false, fsrc(other), KeepBoth))
	if res.Done[0].Path != "/Documents/a (2).jpg" || read(t, f, "/Documents/a (2).jpg") != "OTHER" {
		t.Fatalf("keep: %+v", res)
	}
	oldIno := must(f.Info("/Documents/a.jpg")).Inode
	must(f.Paste("/Documents", false, fsrc(other), Replace))
	if read(t, f, "/Documents/a.jpg") != "OTHER" {
		t.Fatal("replace did not replace")
	}
	if l := f.DeletedLog(); len(l) != 1 || l[0].Inode != oldIno || l[0].SHA256 != sum("AAA") {
		t.Fatalf("replace must log the old file: %+v", l)
	}
	if _, err := f.Paste("/Documents", false, fsrc(other), "bogus"); !errors.Is(err, ErrInvalidArg) {
		t.Fatalf("bad policy = %v", err)
	}

	// cut a file: same inode, gone from the source; cut into its own folder is a no-op
	ino := must(f.Info(b)).Inode
	res = must(f.Paste("/Music", true, fsrc(b), Ask))
	if res.Done[0].Path != "/Music/b.png" || must(f.Info("/Music/b.png")).Inode != ino || ls(t, f, "/Pictures") != "a.jpg, c.pdf" {
		t.Fatalf("cut file: %+v, Pictures=%q", res, ls(t, f, "/Pictures"))
	}
	g = f.Generation()
	if res = must(f.Paste("/Music", true, fsrc("/Music/b.png"), Ask)); res.Done[0].Path != "/Music/b.png" || f.Generation() != g {
		t.Fatalf("cut into same folder: %+v", res)
	}
	// cut with Keep Both renames on the way and leaves no temp name
	upload(t, f, "/Desktop", "c.pdf", "DESK")
	res = must(f.Paste("/Desktop", true, fsrc(c), KeepBoth))
	if res.Done[0].Path != "/Desktop/c (2).pdf" || read(t, f, "/Desktop/c (2).pdf") != "CCC" || raw(t, f, "/Pictures") != "a.jpg" {
		t.Fatalf("cut keep: %+v, Pictures=%q", res, raw(t, f, "/Pictures"))
	}
}

func TestPasteFolders(t *testing.T) {
	f, _ := newFS(t)
	must(f.Mkdir("/Documents", "A"))
	must(f.Mkdir("/Documents/A", "B"))
	upload(t, f, "/Documents/A", "one.txt", "1")
	upload(t, f, "/Documents/A/B", "two.txt", "2")

	// folder into itself / its subfolder: refused, for copy and cut
	for _, dest := range []string{"/Documents/A", "/Documents/A/B"} {
		for _, cut := range []bool{false, true} {
			if _, err := f.Paste(dest, cut, fsrc("/Documents/A"), Ask); !errors.Is(err, ErrIntoItself) {
				t.Fatalf("paste A into %s (cut=%v) = %v, want ErrIntoItself", dest, cut, err)
			}
		}
	}
	if ls(t, f, "/Documents/A") != "B/, one.txt" {
		t.Fatal("refused paste changed something")
	}
	// Replace must not delete a folder that holds the source
	must(f.Mkdir("/Music", "A"))
	upload(t, f, "/Music/A", "A", "a file named like its folder")
	if _, err := f.Paste("/Music", false, fsrc("/Music/A/A"), Replace); !errors.Is(err, ErrIntoItself) {
		t.Fatalf("replace ancestor = %v", err)
	}

	// copy a folder in its own parent → "A (copy)", recursive
	must(f.Paste("/Documents", false, fsrc("/Documents/A"), Ask))
	if ls(t, f, "/Documents/A (copy)/B") != "two.txt" || read(t, f, "/Documents/A (copy)/one.txt") != "1" {
		t.Fatalf("copy folder: %q", ls(t, f, "/Documents"))
	}

	// cut a folder → moved (copy + delete), with a trashed child carried along
	tid := must(f.Trash([]string{"/Documents/A/one.txt"}))[0]
	res := must(f.Paste("/Desktop", true, fsrc("/Documents/A"), Ask))
	if res.Done[0].Path != "/Desktop/A" || ls(t, f, "/Desktop/A/B") != "two.txt" || ls(t, f, "/Documents") != "A (copy)/" {
		t.Fatalf("cut folder: %+v, Documents=%q", res, ls(t, f, "/Documents"))
	}
	if r := f.trashByID(tid); r == nil || r.Dir != "/Desktop/A" || r.PhysDir != "/Desktop/A" {
		t.Fatalf("trashed child after move = %+v", r)
	}
	if got := must(f.Restore([]string{tid}, false)); got[0] != "/Desktop/A/one.txt" || read(t, f, got[0]) != "1" {
		t.Fatalf("restore carried child = %v", got)
	}
	// a plain copy never carries trashed children
	must(f.Trash([]string{"/Desktop/A/one.txt"}))
	must(f.Paste("/Music", false, fsrc("/Desktop/A"), KeepBoth))
	if raw(t, f, "/Music/A (2)") != "B" {
		t.Fatalf("copied trash: %q", raw(t, f, "/Music/A (2)"))
	}
}

func TestPasteTrashAndHostSources(t *testing.T) {
	f, _ := newFS(t)
	p := upload(t, f, "/Pictures", "cat.jpg", "meow")
	id := must(f.Trash([]string{p}))[0]

	// Ctrl+C in Trash → Ctrl+V in Desktop = restore it there
	res := must(f.Paste("/Desktop", false, []Source{{Kind: KindTrash, ID: id}}, Ask))
	if res.Done[0].Path != "/Desktop/cat.jpg" || read(t, f, "/Desktop/cat.jpg") != "meow" || len(f.TrashList()) != 0 {
		t.Fatalf("paste trash: %+v", res)
	}
	if raw(t, f, "/Pictures") != "" {
		t.Fatalf("trash entry left: %q", raw(t, f, "/Pictures"))
	}

	// a trashed folder pasted elsewhere
	must(f.Mkdir("/Documents", "F"))
	upload(t, f, "/Documents/F", "x.txt", "x")
	id = must(f.Trash([]string{"/Documents/F"}))[0]
	must(f.Paste("/Music", false, []Source{{Kind: KindTrash, ID: id}}, Ask))
	if ls(t, f, "/Music/F") != "x.txt" || raw(t, f, "/Documents") != "" || len(f.TrashList()) != 0 {
		t.Fatalf("paste trashed folder: Music/F=%q", ls(t, f, "/Music/F"))
	}

	// a host file (a recovered file) is imported with its hash
	host := filepath.Join(t.TempDir(), "rec.bin")
	os.WriteFile(host, []byte("recovered"), 0o644)
	src := []Source{{Kind: KindHost, HostPath: host, Name: "inode_15.jpg"}}
	must(f.Paste("/Pictures", false, src, Ask))
	res = must(f.Paste("/Pictures", false, src, KeepBoth))
	if res.Done[0].Path != "/Pictures/inode_15 (2).jpg" || must(f.Info(res.Done[0].Path)).SHA256 != sum("recovered") {
		t.Fatalf("host: %+v", res)
	}
	if _, err := f.Paste("/Pictures", false, []Source{{Kind: KindHost, HostPath: "rel/path"}}, Ask); !errors.Is(err, ErrInvalidArg) {
		t.Fatalf("relative host path = %v", err)
	}
	if _, err := f.Paste("/Pictures", false, []Source{{Kind: "nope"}}, Ask); !errors.Is(err, ErrInvalidArg) {
		t.Fatalf("bad kind = %v", err)
	}
}

func TestSaveText(t *testing.T) {
	f, _ := newFS(t)
	p := must(f.NewFile("/Documents", "Untitled Document.txt"))
	if err := f.Star(p, true); err != nil {
		t.Fatal(err)
	}
	old := must(f.Info(p))
	if err := f.SaveText(p, []byte("hello\nworld\n")); err != nil {
		t.Fatal(err)
	}
	cur := must(f.Info(p))
	if read(t, f, p) != "hello\nworld\n" || cur.SHA256 != sum("hello\nworld\n") || cur.Inode == old.Inode || !cur.Starred {
		t.Fatalf("after save: %+v", cur)
	}
	if l := f.DeletedLog(); len(l) != 1 || l[0].Inode != old.Inode || l[0].OriginalPath != p {
		t.Fatalf("save must log the old version: %+v", l)
	}
	if raw(t, f, "/Documents") != "Untitled Document.txt" {
		t.Fatalf("leftover: %q", raw(t, f, "/Documents"))
	}
	if err := f.SaveText("/Documents/new.md", []byte("# hi")); err != nil || read(t, f, "/Documents/new.md") != "# hi" {
		t.Fatalf("save new: %v", err)
	}
	if err := f.SaveText("/Documents", []byte("x")); !errors.Is(err, ErrIsDir) {
		t.Fatalf("save over folder = %v", err)
	}
}

func TestStateFile(t *testing.T) {
	f, tmp := newFS(t)
	p := upload(t, f, "/Pictures", "cat.jpg", "meow")
	if err := f.Star(p, true); err != nil {
		t.Fatal(err)
	}
	id := must(f.Trash([]string{upload(t, f, "/Pictures", "dog.jpg", "woof")}))[0]
	if err := f.Delete([]string{upload(t, f, "/Music", "x.mp3", "la")}); err != nil {
		t.Fatal(err)
	}

	state := filepath.Join(tmp, "web-state.json")
	b := must(os.ReadFile(state))
	for _, key := range []string{`"version": 1`, `"fsUUID"`, `"files"`, `"trash"`, `"deletedLog"`,
		`"restored"`, `"recent"`, `"physicalName": ".trash-` + id} {
		if !bytes.Contains(b, []byte(key)) {
			t.Errorf("state file lacks %s", key)
		}
	}
	if m, _ := filepath.Glob(state + ".*.tmp"); len(m) != 0 {
		t.Fatalf("temp state files left: %v", m)
	}

	// reopen: everything comes back
	g := must(Open(f.img, state))
	if info := must(g.Info(p)); !info.Starred || info.SHA256 != sum("meow") {
		t.Fatalf("reopened info = %+v", info)
	}
	if tl := g.TrashList(); len(tl) != 1 || tl[0].ID != id || len(g.DeletedLog()) != 1 {
		t.Fatalf("reopened trash/log = %+v / %+v", tl, g.DeletedLog())
	}
	if back := must(g.Restore([]string{id}, false)); back[0] != "/Pictures/dog.jpg" {
		t.Fatalf("restore after reopen = %v", back)
	}

	// a state file for another filesystem is replaced by a fresh state
	other := filepath.Join(tmp, "other.json")
	os.WriteFile(other, []byte(`{"version":1,"fsUUID":"not-this-disk","trash":[{"id":"t_x"}]}`), 0o644)
	h := must(Open(f.img, other))
	if len(h.TrashList()) != 0 || h.st.FSUUID == "not-this-disk" {
		t.Fatal("foreign state must be dropped")
	}
	// a corrupt state file is an error, not silently dropped
	os.WriteFile(other, []byte("{not json"), 0o644)
	if _, err := Open(f.img, other); err == nil {
		t.Fatal("corrupt state must fail")
	}
}

// TestConcurrent runs operations from many goroutines; with -race it checks
// that the one mutex covers the state and every debugfs call.
func TestConcurrent(t *testing.T) {
	f, _ := newFS(t)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			dir, err := f.Mkdir("/Documents", fmt.Sprintf("d%d", i))
			if err == nil {
				var p string
				if p, err = f.Upload(dir, "f.txt", strings.NewReader(fmt.Sprint(i))); err == nil {
					f.List("/Documents", false)
					f.Generation()
					_, err = f.Trash([]string{p})
					f.TrashList()
				}
			}
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := len(must(f.List("/Documents", false))); n != 8 || len(f.TrashList()) != 8 {
		t.Fatalf("folders %d, trash %d", n, len(f.TrashList()))
	}
	if err := f.EmptyTrash(); err != nil || len(f.DeletedLog()) != 8 {
		t.Fatalf("empty: %v, log %d", err, len(f.DeletedLog()))
	}
}

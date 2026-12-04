package storage

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"recovery-lab/internal/disk"
	"recovery-lab/internal/ext4"
	"recovery-lab/internal/vfs"
)

func newImage(t *testing.T) (img, state string) {
	t.Helper()
	if !disk.Available() {
		t.Skip("debugfs/mke2fs not installed")
	}
	tmp := t.TempDir()
	skel := filepath.Join(tmp, "skel")
	for _, d := range []string{"Documents", "Pictures"} {
		if err := os.MkdirAll(filepath.Join(skel, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	img = filepath.Join(tmp, "test.img")
	if err := disk.Create(img, 16, skel); err != nil {
		t.Fatal(err)
	}
	return img, filepath.Join(tmp, "state.json")
}

func TestVirtualDisk(t *testing.T) {
	testStorage(t, func(t *testing.T) Storage {
		f, err := vfs.Open(newImage(t))
		if err != nil {
			t.Fatal(err)
		}
		return VirtualDisk{f}
	})
}

func TestImageSource(t *testing.T) {
	img, _ := newImage(t)
	s := NewImageSource(img)
	testSource(t, s)
	if d := s.Describe(); d != (SourceInfo{ID: Virtual, Name: "Virtual disk", Image: "test.img"}) {
		t.Fatalf("%+v", d)
	}
	if _, _, err := NewImageSource(img + ".missing").ReaderAt(); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

// testSource checks what every Source must do. s holds an ext4 filesystem.
func testSource(t *testing.T, s Source) {
	r, size, err := s.ReaderAt()
	if err != nil {
		t.Fatal(err)
	}
	if w, ok := r.(io.WriterAt); ok {
		if _, err := w.WriteAt([]byte{0}, size-1); err == nil {
			t.Fatal("a source must be read-only")
		}
	}
	dev, err := ext4.New(r, size)
	if err != nil || dev.SB.BlocksCount*uint64(dev.SB.BlockSize) > uint64(size) {
		t.Fatal(err)
	}
	if err := dev.Close(); err != nil { // the source stays open
		t.Fatal(err)
	}
	if _, err := r.ReadAt(make([]byte, 16), size-16); err != nil {
		t.Fatal(err)
	}
	if d := s.Describe(); d.ID == "" || d.Name == "" || d.Image == "" {
		t.Fatalf("%+v", d)
	}
	for range 2 {
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// testStorage checks what every Storage must do. open returns an empty one
// with the folders /Documents and /Pictures.
func testStorage(t *testing.T, open func(t *testing.T) Storage) {
	s := open(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	is := func(err, want error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Fatalf("error %v, want %v", err, want)
		}
	}
	create := func(dir, name, text string) string {
		t.Helper()
		p, err := s.Create(dir, name, strings.NewReader(text))
		must(err)
		return p
	}
	read := func(f *os.File, err error) string {
		t.Helper()
		must(err)
		defer f.Close()
		b, err := io.ReadAll(f)
		must(err)
		return string(b)
	}
	names := func(dir string) string {
		t.Helper()
		es, err := s.List(dir, true)
		must(err)
		var out []string
		for _, e := range es {
			out = append(out, e.Name)
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	want := func(got, want string) {
		t.Helper()
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	fs := func(paths ...string) (srcs []vfs.Source) {
		for _, p := range paths {
			srcs = append(srcs, vfs.Source{Kind: vfs.KindFS, Path: p})
		}
		return srcs
	}

	// folders and files
	want(names("/"), "Documents Pictures")
	p, err := s.Mkdir("/Documents", "Work")
	must(err)
	want(p, "/Documents/Work")
	_, err = s.Mkdir("/Documents", "Work")
	is(err, vfs.ErrExists)
	want(create("/Documents", "a.txt", "one"), "/Documents/a.txt")
	want(create("/Documents", "a.txt", "two"), "/Documents/a (2).txt")
	want(names("/Documents"), "Work a (2).txt a.txt")
	want(read(s.Open("/Documents/a (2).txt")), "two")
	_, err = s.Open("/Documents/none")
	is(err, vfs.ErrNotFound)
	_, err = s.Open("/Documents/Work")
	is(err, vfs.ErrIsDir)
	in, err := s.Stat("/Documents/a.txt")
	must(err)
	if in.Name != "a.txt" || in.Size != 3 || in.IsDir || len(in.SHA256) != 64 {
		t.Fatalf("%+v", in)
	}
	big := bytes.Repeat([]byte("0123456789abcdef"), 1<<14)
	create("/Pictures", "big.bin", string(big))
	want(read(s.Open("/Pictures/big.bin")), string(big))

	must(s.SaveText("/Documents/a.txt", []byte("new text")))
	want(read(s.Open("/Documents/a.txt")), "new text")
	p, err = s.Rename("/Documents/a.txt", "b.txt")
	must(err)
	want(p, "/Documents/b.txt")
	_, err = s.Rename("/Documents/b.txt", "a (2).txt")
	is(err, vfs.ErrExists)

	// copy and move
	res, err := s.Copy(fs("/Documents/b.txt"), "/Documents", vfs.Ask)
	must(err)
	want(res.Done[0].Path, "/Documents/b (copy).txt")
	res, err = s.Move(fs("/Documents/b (copy).txt"), "/Documents/Work", vfs.Ask)
	must(err)
	want(res.Done[0].Path, "/Documents/Work/b (copy).txt")
	want(names("/Documents"), "Work a (2).txt b.txt")
	create("/Pictures", "b.txt", "other")
	res, err = s.Copy(fs("/Documents/b.txt"), "/Pictures", vfs.Ask)
	must(err)
	if len(res.Done) != 0 || len(res.Conflicts) != 1 {
		t.Fatalf("%+v", res)
	}
	want(read(s.Open("/Pictures/b.txt")), "other")
	_, err = s.Copy(fs("/Documents/b.txt"), "/Pictures", vfs.Replace)
	must(err)
	want(read(s.Open("/Pictures/b.txt")), "new text")
	_, err = s.Move(fs("/Documents/Work"), "/Documents/Work", vfs.Ask)
	is(err, vfs.ErrIntoItself)

	// stars, recent, search
	must(s.Star("/Documents/b.txt", true))
	es, err := s.Starred()
	must(err)
	if len(es) != 1 || es[0].Path != "/Documents/b.txt" || !es[0].Starred {
		t.Fatalf("%+v", es)
	}
	if es, err = s.Recent(); err != nil || len(es) == 0 {
		t.Fatal(es, err)
	}
	if es, err = s.Search("/", "BIG"); err != nil || len(es) != 1 || es[0].Path != "/Pictures/big.bin" {
		t.Fatal(es, err)
	}

	// Trash
	ids, err := s.Trash([]string{"/Documents/b.txt", "/Pictures/big.bin", "/Pictures/b.txt"})
	must(err)
	want(names("/Pictures"), "")
	if l := s.ListTrash(); len(ids) != 3 || len(l) != 3 {
		t.Fatal(ids, l)
	}
	f, name, err := s.OpenTrash(ids[0])
	want(read(f, err), "new text")
	want(name, "b.txt")
	paths, err := s.Restore(ids[:1], false)
	must(err)
	want(strings.Join(paths, " "), "/Documents/b.txt")
	want(read(s.Open("/Documents/b.txt")), "new text")
	must(s.DeleteTrash(ids[1:2]))
	_, _, err = s.OpenTrash(ids[1])
	is(err, vfs.ErrNotFound)
	must(s.EmptyTrash())
	if l := s.ListTrash(); len(l) != 0 {
		t.Fatal(l)
	}
	must(s.DeletePermanently([]string{"/Documents/Work", "/Documents/b.txt"}))
	want(names("/Documents"), "a (2).txt")

	u, err := s.Usage()
	must(err)
	if u.Total <= 0 || u.Free <= 0 || u.Used != u.Total-u.Free {
		t.Fatalf("%+v", u)
	}
}

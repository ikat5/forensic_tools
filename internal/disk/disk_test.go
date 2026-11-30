package disk

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"recovery-lab/internal/ext4"
	"recovery-lab/internal/scanner"
)

// newImage makes a fresh 16 MB image with a small Ubuntu-like skeleton.
func newImage(t *testing.T) (img, tmp string) {
	t.Helper()
	if !Available() {
		t.Skip("debugfs/mke2fs not installed")
	}
	tmp = t.TempDir()
	skel := filepath.Join(tmp, "skel")
	for _, d := range []string{"Documents", "Pictures"} {
		if err := os.MkdirAll(filepath.Join(skel, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	img = filepath.Join(tmp, "web.img")
	if err := Create(img, 16, skel); err != nil {
		t.Fatalf("Create: %v", err)
	}
	return img, tmp
}

// hostFile writes n random bytes framed as a JPEG and returns path and bytes.
func hostFile(t *testing.T, dir, name string, n int) (string, []byte) {
	t.Helper()
	data := make([]byte, n)
	rand.Read(data)
	copy(data, []byte{0xFF, 0xD8, 0xFF, 0xE0})
	copy(data[n-2:], []byte{0xFF, 0xD9})
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p, data
}

func find(es []Entry, name string) (Entry, bool) {
	for _, e := range es {
		if e.Name == name {
			return e, true
		}
	}
	return Entry{}, false
}

func TestLifecycleAndRecovery(t *testing.T) {
	img, tmp := newImage(t)

	if err := Create(img, 16, ""); !errors.Is(err, ErrExists) {
		t.Fatalf("Create over existing image: got %v, want ErrExists", err)
	}
	uuid, err := UUID(img)
	if err != nil || len(uuid) != 36 {
		t.Fatalf("UUID = %q, %v", uuid, err)
	}
	total, free, err := Usage(img)
	if err != nil || total != 16<<20 || free <= 0 || free >= total {
		t.Fatalf("Usage = %d, %d, %v", total, free, err)
	}

	// mkdir
	if err := Mkdir(img, "/Documents", "Holiday 2026"); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if err := Mkdir(img, "/Documents", "Holiday 2026"); !errors.Is(err, ErrExists) {
		t.Fatalf("Mkdir twice: got %v, want ErrExists", err)
	}
	if err := Mkdir(img, "/Nope", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Mkdir in missing folder: got %v, want ErrNotFound", err)
	}
	odd := "a b'c (x) & @ #,+"
	if err := Mkdir(img, "/", odd); err != nil {
		t.Fatalf("Mkdir %q: %v", odd, err)
	}

	// write
	const photo = "My Photo (1).jpg"
	host, data := hostFile(t, tmp, "src.jpg", 200_000)
	ino, err := Write(img, host, "/Pictures", photo)
	if err != nil || ino == 0 {
		t.Fatalf("Write: ino=%d err=%v", ino, err)
	}
	if _, err := Write(img, host, "/Pictures", photo); !errors.Is(err, ErrExists) {
		t.Fatalf("Write twice: got %v, want ErrExists", err)
	}
	if _, err := Write(img, host, "/Nope", "x.jpg"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Write into missing folder: got %v, want ErrNotFound", err)
	}
	if _, err := Stat(img, "/x.jpg"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("failed write must not land in /: %v", err)
	}

	// list + stat
	es, err := List(img, "/Pictures")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	e, ok := find(es, photo)
	if !ok || e.IsDir || e.Size != int64(len(data)) || e.Inode != ino {
		t.Fatalf("List entry = %+v (found %v), want inode %d size %d", e, ok, ino, len(data))
	}
	root, _ := List(img, "/")
	if d, ok := find(root, "Documents"); !ok || !d.IsDir {
		t.Fatalf("root listing missing Documents folder: %+v", root)
	}
	if _, ok := find(root, odd); !ok {
		t.Fatalf("root listing missing %q", odd)
	}
	info, err := Stat(img, "/Pictures/"+photo)
	if err != nil || info.Inode != ino || info.IsDir || info.Size != int64(len(data)) ||
		info.Links != 1 || info.Mtime.IsZero() {
		t.Fatalf("Stat = %+v, %v", info, err)
	}

	// dump
	back := filepath.Join(tmp, "back.jpg")
	if err := Dump(img, "/Pictures/"+photo, back); err != nil {
		t.Fatalf("Dump: %v", err)
	}
	if got, _ := os.ReadFile(back); !bytes.Equal(got, data) {
		t.Fatal("Dump bytes differ")
	}

	// rename a folder (with a file inside) and a file
	inner, _ := hostFile(t, tmp, "inner.jpg", 10_000)
	if _, err := Write(img, inner, "/Documents/Holiday 2026", "inner.jpg"); err != nil {
		t.Fatal(err)
	}
	if err := Rename(img, "/Documents", "Holiday 2026", "Trip 2026"); err != nil {
		t.Fatalf("Rename folder: %v", err)
	}
	if _, err := Stat(img, "/Documents/Holiday 2026"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old folder name still there: %v", err)
	}
	if in, err := Stat(img, "/Documents/Trip 2026"); err != nil || !in.IsDir || in.Links != 2 {
		t.Fatalf("renamed folder: %+v, %v", in, err)
	}
	if _, err := Stat(img, "/Documents/Trip 2026/inner.jpg"); err != nil {
		t.Fatalf("file inside renamed folder: %v", err)
	}
	if err := Mkdir(img, "/Documents", "Other"); err != nil {
		t.Fatal(err)
	}
	if err := Rename(img, "/Documents", "Trip 2026", "Other"); !errors.Is(err, ErrExists) {
		t.Fatalf("Rename onto existing folder: got %v, want ErrExists", err)
	}
	if _, err := Stat(img, "/Documents/Other/Trip 2026"); !errors.Is(err, ErrNotFound) {
		t.Fatal("Rename onto a folder must not link inside it")
	}
	if err := Rename(img, "/Documents", "missing", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Rename missing: got %v, want ErrNotFound", err)
	}

	// move a file between folders
	if err := MoveFile(img, "/Documents/Trip 2026", "inner.jpg", "/Documents/Other"); err != nil {
		t.Fatalf("MoveFile: %v", err)
	}
	if _, err := Stat(img, "/Documents/Other/inner.jpg"); err != nil {
		t.Fatalf("moved file missing: %v", err)
	}
	if _, err := Stat(img, "/Documents/Trip 2026/inner.jpg"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("moved file still at source: %v", err)
	}
	if err := MoveFile(img, "/Documents", "Trip 2026", "/Pictures"); !errors.Is(err, ErrInvalidArg) {
		t.Fatalf("MoveFile of a folder: got %v, want ErrInvalidArg", err)
	}

	// rmdir
	if err := Rmdir(img, "/Documents/Other"); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("Rmdir non-empty: got %v, want ErrNotEmpty", err)
	}
	if err := Rmdir(img, "/Documents/Trip 2026"); err != nil {
		t.Fatalf("Rmdir empty: %v", err)
	}
	if err := Remove(img, "/Documents"); err == nil {
		t.Fatal("Remove on a folder must fail")
	}

	// rm, then the scanner must find the photo with the same SHA-256
	if err := Remove(img, "/Pictures/"+photo); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := Stat(img, "/Pictures/"+photo); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed file still there: %v", err)
	}
	dev, err := ext4.Open(img)
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	sc, err := scanner.New(dev, scanner.Options{DoInode: true, DoJournal: true, OutDir: filepath.Join(tmp, "out")})
	if err != nil {
		t.Fatal(err)
	}
	results, err := sc.Run()
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	want := hex.EncodeToString(sum[:])
	for _, r := range results {
		if r.SHA256 == want {
			t.Logf("recovered %q inode %d via %s, sha256 %s", r.Name, r.Inode, r.Method, r.SHA256)
			if r.Inode != ino {
				t.Errorf("recovered inode %d, want %d", r.Inode, ino)
			}
			return
		}
	}
	t.Fatalf("scanner did not recover %s (sha256 %s); got %d results", photo, want, len(results))
}

func TestRejectsUnsafeArguments(t *testing.T) {
	img, tmp := newImage(t)
	host, _ := hostFile(t, tmp, "a.jpg", 5000)
	if _, err := Write(img, host, "/Pictures", "victim.jpg"); err != nil {
		t.Fatal(err)
	}
	bad := []string{
		`quote".jpg`,
		"x\"\nrm \"/Pictures/victim.jpg", // newline injection of a second command
		"line\nbreak",
		"cr\rname",
		`back\slash`,
		"ctrl\x01char",
		"del\x7f",
		"",
		"a/b",
		"..",
	}
	for _, name := range bad {
		if err := Mkdir(img, "/Documents", name); !errors.Is(err, ErrInvalidArg) {
			t.Errorf("Mkdir(%q) = %v, want ErrInvalidArg", name, err)
		}
		if _, err := Write(img, host, "/Documents", name); !errors.Is(err, ErrInvalidArg) {
			t.Errorf("Write(%q) = %v, want ErrInvalidArg", name, err)
		}
		if err := Rename(img, "/Pictures", "victim.jpg", name); !errors.Is(err, ErrInvalidArg) {
			t.Errorf("Rename(%q) = %v, want ErrInvalidArg", name, err)
		}
		if err := Remove(img, "/Pictures/"+name); name != "" && name != ".." && name != "a/b" &&
			!errors.Is(err, ErrInvalidArg) {
			t.Errorf("Remove(%q) = %v, want ErrInvalidArg", name, err)
		}
	}
	for _, p := range []string{"relative/path", "/a\nb", `/a"b`} {
		if _, err := List(img, p); !errors.Is(err, ErrInvalidArg) {
			t.Errorf("List(%q) = %v, want ErrInvalidArg", p, err)
		}
	}
	if _, err := Write(img, "/tmp/x\nrm \"/Pictures/victim.jpg", "/Pictures", "y.jpg"); !errors.Is(err, ErrInvalidArg) {
		t.Errorf("Write with bad host path = %v, want ErrInvalidArg", err)
	}
	if _, err := Stat(img, "/Pictures/victim.jpg"); err != nil {
		t.Fatalf("victim.jpg must survive every rejected call: %v", err)
	}
	if es, _ := List(img, "/Documents"); len(es) != 0 {
		t.Fatalf("rejected calls created entries: %+v", es)
	}
}

func TestWriteNoSpaceCleansUp(t *testing.T) {
	img, tmp := newImage(t)
	_, free, err := Usage(img)
	if err != nil {
		t.Fatal(err)
	}
	host, _ := hostFile(t, tmp, "big.bin", int(free)+(2<<20))
	if _, err := Write(img, host, "/", "big.bin"); !errors.Is(err, ErrNoSpace) {
		t.Fatalf("Write too-big file: got %v, want ErrNoSpace", err)
	}
	if _, err := Stat(img, "/big.bin"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("truncated big.bin left behind: %v", err)
	}
	if _, after, _ := Usage(img); after < free-(64<<10) {
		t.Fatalf("free space not given back: before %d, after %d", free, after)
	}
}

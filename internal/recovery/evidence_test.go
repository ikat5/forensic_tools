package recovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

var bg = context.Background()

// TestDiskMap: the fresh 32 MB image starts with metadata and inode tables and
// has a journal; a 1 MB upload turns exactly its free cells into used ones.
func TestDiskMap(t *testing.T) {
	f := newFS(t)
	r := newRecovery(t, f)
	defer r.Close()
	before := must(r.DiskMap(bg, 0)) // too small: clamped
	if len(before.Cells) > minCells {
		t.Fatalf("cells = %d", len(before.Cells))
	}
	before = must(r.DiskMap(bg, DefaultCells))
	if before.TotalBlocks != 8192 || before.BlockSize != 4096 || before.BlocksPerCell != 15 || len(before.Cells) != 547 || before.Image != "web.img" {
		t.Fatalf("map = %+v", before)
	}
	if before.Cells[0] != 'M' || !strings.HasPrefix(strings.TrimLeft(before.Cells, "M"), "I") || strings.Count(before.Cells, "J") < 60 {
		t.Fatalf("fresh image: %s", before.Cells) // the smallest journal is 1024 blocks = 68 cells
	}
	if len(before.Groups) != 1 || before.Groups[0] != (GroupSpan{0, 546}) {
		t.Fatalf("groups = %+v", before.Groups)
	}

	if _, err := f.Upload("/Pictures", "big.bin", bytes.NewReader(random(1<<20))); err != nil {
		t.Fatal(err)
	}
	after := must(r.DiskMap(bg, DefaultCells))
	if after.Generation == before.Generation {
		t.Fatal("the map of the old generation was reused")
	}
	turned := 0
	for i := range after.Cells {
		if before.Cells[i] != after.Cells[i] {
			if before.Cells[i] != 'F' || after.Cells[i] != 'U' {
				t.Errorf("cell %d: %c → %c", i, before.Cells[i], after.Cells[i])
			}
			turned++
		}
	}
	if turned < 16 || turned > 18 { // 256 blocks in cells of 15
		t.Errorf("%d cells turned to U, want about 17", turned)
	}
}

func TestLayoutCells(t *testing.T) {
	l := &layout{perGroup: 16, class: []byte("MIUU" + "JUFF" + "UUFF" + "UFFF" + "FF")}
	if m := l.diskMap(5); m.Cells != "MJUFF" || m.BlocksPerCell != 4 || !reflect.DeepEqual(m.Groups, []GroupSpan{{0, 3}, {4, 4}}) {
		t.Errorf("map = %+v", m)
	}
	if c := l.cellsOf([][2]uint64{{6, 4}, {3, 2}}, 4); !reflect.DeepEqual(c, []int{1, 2, 0}) {
		t.Errorf("cellsOf = %v", c)
	}
	if a := l.allocated([][2]uint64{{7, 4}, {12, 100}}); !reflect.DeepEqual(a, [][2]uint64{{8, 2}, {12, 1}}) {
		t.Errorf("allocated = %v", a)
	}
	for g, want := range map[uint32]bool{0: true, 1: true, 2: false, 3: true, 5: true, 6: false, 9: true, 15: false, 49: true} {
		if hasBackup(g) != want {
			t.Errorf("hasBackup(%d) = %v", g, !want)
		}
	}
}

// TestEvidence: a whole file, and one whose blocks a newer file took. debugfs
// gives a new file the lowest free inode and blocks, so big.bin takes the inode
// of first.jpg, and the blocks of first.jpg and then of photo.jpg.
func TestEvidence(t *testing.T) {
	f := newFS(t)
	jpg := func(n int) []byte { return cat([]byte{0xFF, 0xD8, 0xFF, 0xE0}, random(n), []byte{0xFF, 0xD9}) }
	first, photo, whole := jpg(100000), jpg(400000), jpg(50000)
	uploadAll(t, f, []file{{"/Pictures/first.jpg", first}, {"/Pictures/photo.jpg", photo}, {"/Documents/whole.jpg", whole}})
	if err := f.Delete([]string{"/Pictures/first.jpg", "/Pictures/photo.jpg", "/Documents/whole.jpg"}); err != nil {
		t.Fatal(err)
	}
	uploadAll(t, f, []file{{"/Desktop/big.bin", random(200000)}})

	r := newRecovery(t, f)
	defer r.Close()
	dm := must(r.DiskMap(bg, DefaultCells))
	byName := map[string]Item{}
	for _, it := range must(r.Scan("image", false, false)).Items {
		byName[it.Name] = it
	}

	e := byName["whole.jpg"].Evidence
	if e == nil || e.Status != Identical || e.FoundIn != "inode-table" || e.NameFrom != "delete-log" || e.OriginalPath != "/Documents" ||
		e.DeletedAt == nil || !strings.HasPrefix(e.FirstBytes, "FFD8FFE0") || e.DetectedType != "JPEG" ||
		e.SHA256 != shaOf(whole) || e.UploadSHA256 == nil || *e.UploadSHA256 != e.SHA256 ||
		len(e.OverwrittenCells) != 0 || e.OverwrittenBlocks != 0 {
		t.Fatalf("whole.jpg: %+v", e)
	}
	if e.Extents[0][1] != 13 || len(e.Cells) == 0 || uint64(e.Cells[0]) != e.Extents[0][0]/dm.BlocksPerCell {
		t.Errorf("whole.jpg pieces: %v in cells %v", e.Extents, e.Cells)
	}
	if c := dm.Cells[e.CardCell]; c != 'I' && c != 'M' {
		t.Errorf("the index card is in a %c cell", c)
	}

	e = byName["photo.jpg"].Evidence
	if e == nil || e.Status != Damaged || len(e.OverwrittenCells) == 0 || e.OverwrittenBlocks == 0 ||
		e.UploadSHA256 == nil || *e.UploadSHA256 != shaOf(photo) || e.SHA256 == shaOf(photo) {
		t.Fatalf("photo.jpg: %+v", e)
	}
	if uint64(len(e.OverwrittenCells)) > e.OverwrittenBlocks || len(e.OverwrittenCells) >= len(e.Cells) {
		t.Errorf("photo.jpg: overwritten %v of %v", e.OverwrittenCells, e.Cells)
	}
}

// decode returns the recorded events as "name" or "name:stage" lines.
func sequence(t *testing.T, rec *Recording) (seq []string, msgs []message) {
	t.Helper()
	for i := 0; ; {
		evs, closed, wait := rec.From(i)
		for _, e := range evs {
			var m message
			if err := json.Unmarshal(e.Data, &m); err != nil {
				t.Fatal(err)
			}
			seq, msgs = append(seq, e.Name+":"+m.Stage), append(msgs, m)
		}
		i += len(evs)
		if closed && len(evs) == 0 {
			return seq, msgs
		}
		if len(evs) == 0 {
			select {
			case <-wait:
			case <-time.After(20 * time.Second):
				t.Fatal("no event for 20 s")
			}
		}
	}
}

func TestScanEvents(t *testing.T) {
	f := newFS(t)
	png := cat([]byte("\x89PNG\r\n\x1a\n"), random(5000))
	uploadAll(t, f, []file{{"/Desktop/keep.png", png}, {"/Pictures/copy.png", png}, {"/Pictures/lost.pdf", []byte("%PDF-1.4 x %%EOF")}})
	if err := f.Delete([]string{"/Pictures/copy.png", "/Pictures/lost.pdf"}); err != nil {
		t.Fatal(err)
	}
	r := newRecovery(t, f)
	defer r.Close()
	id, cached := r.Start(false)
	if cached {
		t.Fatal("first scan cannot be cached")
	}
	rec := must(r.Recording(id))
	live, msgs := sequence(t, rec) // read while it runs
	late, _ := sequence(t, rec)    // and again from the start
	if !reflect.DeepEqual(live, late) || live[len(live)-1] != "done:done" {
		t.Fatalf("live %v\nlate %v", live, late)
	}
	found, verified := map[string]*foundInfo{}, map[string]string{}
	for _, m := range msgs {
		if m.Found != nil {
			found[m.Found.Name] = m.Found
		}
		if m.Verify != nil {
			verified[m.Verify.SHA256] = m.Verify.Status
		}
	}
	if len(found) != 2 || !found["copy.png"].Hidden || found["lost.pdf"].Hidden || found["lost.pdf"].Type != "pdf" {
		t.Fatalf("found = %+v", found)
	}
	if verified[found["lost.pdf"].SHA256] != Identical {
		t.Fatalf("verified = %v", verified)
	}
}

func TestCancelScan(t *testing.T) {
	f := newFS(t)
	r := newRecovery(t, f)
	defer r.Close()
	// hold the disk, so the scan is still waiting when it is cancelled
	hold, held := make(chan struct{}), make(chan struct{})
	go f.WithLock(func(string, uint64) error { close(held); <-hold; return nil })
	<-held
	id, _ := r.Start(true)
	if again, _ := r.Start(true); again != id {
		t.Error("a running scan must be shared")
	}
	if err := r.Cancel(id); err != nil {
		t.Fatal(err)
	}
	if again, _ := r.Start(true); again == id {
		t.Error("a cancelled scan must not be shared")
	}
	close(hold)
	if _, err := r.Results(bg, id, "all", false); !errors.Is(err, ErrCancelled) {
		t.Fatalf("results of a cancelled scan: %v", err)
	}
	rec := must(r.Recording(id))
	if seq, _ := sequence(t, rec); !reflect.DeepEqual(seq, []string{"error:"}) {
		t.Fatalf("events = %v", seq)
	}
	if _, err := r.Results(bg, "s_nope", "all", false); !errors.Is(err, ErrStaleScan) {
		t.Fatalf("unknown scan: %v", err)
	}
}

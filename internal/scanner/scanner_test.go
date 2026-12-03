package scanner

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"recovery-lab/internal/disk"
	"recovery-lab/internal/ext4"
	"recovery-lab/internal/report"
)

// newImage makes a 32 MB ext4 image with a live file and four deleted ones.
func newImage(t *testing.T) string {
	t.Helper()
	if !disk.Available() {
		t.Skip("debugfs/mke2fs not installed")
	}
	tmp := t.TempDir()
	skel := filepath.Join(tmp, "skel")
	if err := os.MkdirAll(filepath.Join(skel, "Pictures"), 0o755); err != nil {
		t.Fatal(err)
	}
	img := filepath.Join(tmp, "t.img")
	if err := disk.Create(img, 32, skel); err != nil {
		t.Fatal(err)
	}
	random := func(n int) []byte { b := make([]byte, n); rand.Read(b); return b }
	join := func(p ...[]byte) []byte { return bytes.Join(p, nil) }
	files := []struct {
		name string
		data []byte
	}{
		{"live.png", join([]byte("\x89PNG\r\n\x1a\n"), random(9000))},
		{"a.jpg", join([]byte{0xFF, 0xD8, 0xFF, 0xE0}, random(300000), []byte{0xFF, 0xD9})},
		{"b.pdf", join([]byte("%PDF-1.4\n"), random(50000), []byte("\n%%EOF\n"))},
		{"c.txt", []byte("plain text, less than one block\n")},
		{"d.bin", random(12345)},
	}
	for _, f := range files {
		host := filepath.Join(tmp, f.name)
		if err := os.WriteFile(host, f.data, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := disk.Write(img, host, "/Pictures", f.name); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range files[1:] {
		if err := disk.Remove(img, path.Join("/Pictures", f.name)); err != nil {
			t.Fatal(err)
		}
	}
	return img
}

func run(t *testing.T, img string, opt Options) ([]report.Result, error) {
	t.Helper()
	dev, err := ext4.Open(img)
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	opt.OutDir, opt.DoInode, opt.DoJournal, opt.DoCarve = t.TempDir(), true, true, true
	sc, err := New(dev, opt)
	if err != nil {
		t.Fatal(err)
	}
	res, err := sc.Run()
	for i := range res { // the folder differs per run, the name inside must not
		res[i].OutPath, _ = filepath.Rel(opt.OutDir, res[i].OutPath)
	}
	return res, err
}

func TestProgress(t *testing.T) {
	img := newImage(t)
	plain, err := run(t, img, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(plain) < 5 { // four deleted files, and the live png again from carving
		t.Fatalf("%d results: %+v", len(plain), plain)
	}

	var events []Event
	start := time.Now()
	got, err := run(t, img, Options{Progress: func(e Event) { events = append(events, e) }})
	took := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, plain) {
		t.Fatalf("Progress changed the results:\n%+v\n%+v", got, plain)
	}

	var stages []string
	found, verified := map[string]FoundFile{}, map[string]VerifyInfo{}
	progress, inodeBlocks, inodesDone := 0, uint64(0), uint64(0)
	for _, e := range events {
		switch e.Kind {
		case KindStage:
			stages = append(stages, e.Stage)
		case KindProgress:
			progress++
			if e.Stage == StageInodes {
				inodesDone = e.Done
				for _, b := range e.Blocks {
					inodeBlocks += b[1]
				}
			}
		case KindFound:
			if _, dup := found[e.Found.Result.SHA256]; dup {
				t.Errorf("found twice: %+v", e.Found)
			}
			found[e.Found.Result.SHA256] = *e.Found
		case KindVerify:
			if _, ok := found[e.Verify.SHA256]; !ok {
				t.Errorf("verify before found: %+v", e.Verify)
			}
			verified[e.Verify.SHA256] = *e.Verify
		}
	}
	if want := []string{StageOpen, StageInodes, StageExtents, StageJournal, StageCarve, StageVerify}; !reflect.DeepEqual(stages, want) {
		t.Errorf("stages = %v, want %v", stages, want)
	}
	if last := events[len(events)-1]; last.Kind != KindDone {
		t.Errorf("last event = %+v, want done", last)
	}
	// 30 a second, plus the one that closes each stage or comes before a find
	if limit := int(took/minGap) + 2*len(stages) + len(found) + 1; progress > limit {
		t.Errorf("%d progress events in %v, limit %d", progress, took, limit)
	}
	dev, err := ext4.Open(img)
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	sb := dev.SB
	if want := uint64(sb.InodesCount) * uint64(sb.InodeSize) / uint64(sb.BlockSize); inodeBlocks != want || inodesDone != uint64(sb.InodesCount) {
		t.Errorf("inode stage: %d blocks and %d inodes reported, want %d and %d (throttling must not lose ranges)",
			inodeBlocks, inodesDone, want, sb.InodesCount)
	}

	if len(found) != len(plain) || len(verified) != len(plain) {
		t.Fatalf("%d found, %d verified, %d results", len(found), len(verified), len(plain))
	}
	for _, r := range got {
		f, v := found[r.SHA256], verified[r.SHA256]
		if f.Inode != r.Inode || f.Size != r.Size || !reflect.DeepEqual(f.Extents, r.Extents) || v.Type != r.Format {
			t.Errorf("events of %s: %+v %+v", r.OutPath, f, v)
		}
		blocks := uint64(0)
		for _, x := range r.Extents {
			blocks += x[1]
		}
		if want := (r.Size + uint64(sb.BlockSize) - 1) / uint64(sb.BlockSize); blocks != want || r.Extents[0][0] != r.FirstBlk {
			t.Errorf("%s: extents %v hold %d blocks, want %d", r.OutPath, r.Extents, blocks, want)
		}
		if r.Name == "a.jpg" && (v.FirstBytes[:8] != "FFD8FFE0" || f.FoundIn != "inode-table" || f.CardBlock == 0) {
			t.Errorf("a.jpg: %+v %+v", f, v)
		}
		if r.Method == report.MethodCarve && (f.FoundIn != "carving" || f.CardBlock != 0) {
			t.Errorf("carved: %+v", f)
		}
	}
}

func TestCancel(t *testing.T) {
	img := newImage(t)
	for _, stage := range []string{StageOpen, StageInodes, StageExtents, StageJournal, StageCarve} {
		ctx, cancel := context.WithCancel(context.Background())
		var after []string
		_, err := run(t, img, Options{Ctx: ctx, Progress: func(e Event) {
			if ctx.Err() != nil && e.Kind == KindStage || e.Kind == KindDone {
				after = append(after, e.Stage)
			}
			if e.Kind == KindStage && e.Stage == stage {
				cancel()
			}
		}})
		cancel()
		if !errors.Is(err, context.Canceled) {
			t.Errorf("cancel in %s: err = %v", stage, err)
		}
		if len(after) > 1 || (len(after) == 1 && after[0] != StageExtents) { // extents follows inodes inside one pass
			t.Errorf("cancel in %s still entered %v", stage, after)
		}
	}
}

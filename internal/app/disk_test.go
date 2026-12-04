package app

import (
	"os"
	"path/filepath"
	"testing"

	"recovery-lab/internal/disk"
)

func TestPrepare(t *testing.T) {
	if !disk.Available() {
		t.Skip("debugfs/mke2fs not installed")
	}
	if err := Prepare(Config{Image: filepath.Join(t.TempDir(), "lab.img"), SizeMB: 16}); err == nil {
		t.Fatal("lab.img must be refused")
	}
	if err := Prepare(Config{Storage: "home", Image: filepath.Join(t.TempDir(), "web.img"), SizeMB: 16}); err == nil {
		t.Fatal("an unknown storage must be refused")
	}
	tmp := t.TempDir()
	c := Config{Image: filepath.Join(tmp, "web.img"), State: filepath.Join(tmp, "web-state.json"), SizeMB: 16}
	if err := Prepare(c); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(c.Image + ".*"); len(left) > 0 {
		t.Fatalf("left behind: %v", left)
	}
	uuid1, _ := disk.UUID(c.Image)
	if err := Prepare(c); err != nil { // existing image: kept
		t.Fatal(err)
	}
	if u, _ := disk.UUID(c.Image); u != uuid1 {
		t.Fatal("an existing image must not be recreated")
	}
	os.WriteFile(c.State, []byte("{}"), 0o644)
	c.Reset = true
	if err := Prepare(c); err != nil {
		t.Fatal(err)
	}
	if u, _ := disk.UUID(c.Image); u == uuid1 {
		t.Fatal("--reset must create a fresh image")
	}
	if _, err := os.Stat(c.State); !os.IsNotExist(err) {
		t.Fatal("--reset must delete the state file")
	}
	if StatePath("disk/web.img") != "disk/web-state.json" {
		t.Fatal(StatePath("disk/web.img"))
	}
	for name, want := range map[string]string{"a.jpg": "Pictures", "b.mp3": "Music", "c.mp4": "Videos",
		"d.pdf": "Documents", "e.xlsx": "Documents", "f.tar.gz": "Downloads", "g.go": "Downloads"} {
		if got := seedFolder(name); got != want {
			t.Errorf("seedFolder(%s) = %s, want %s", name, got, want)
		}
	}
}

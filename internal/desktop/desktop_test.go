package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"recovery-lab/internal/app"
	"recovery-lab/internal/disk"
)

func TestPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	var c app.Config
	if err := DiskPaths(&c); err != nil || c.Image != home+"/.local/share/files-recovery/virtual-disk.img" || c.State != home+"/.local/share/files-recovery/state.json" {
		t.Fatalf("%+v %v", c, err)
	}
	if f, err := SettingsFile(); err != nil || f != home+"/.config/files-recovery/settings.json" {
		t.Fatal(f, err)
	}
	c = app.Config{Image: "/x/test.img"}
	if err := DiskPaths(&c); err != nil || c.Image != "/x/test.img" || filepath.Dir(c.State) != "/x" {
		t.Fatalf("%+v %v", c, err)
	}

	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	os.MkdirAll(filepath.Join(tmp, "files-recovery-crashed", "scan"), 0o755)
	os.MkdirAll(filepath.Join(tmp, "files-recovery-999999999-1"), 0o755) // no such process
	running := fmt.Sprintf("files-recovery-%d-1", os.Getppid())
	os.MkdirAll(filepath.Join(tmp, running), 0o755)
	clean, err := UseTempDir()
	if err != nil {
		t.Fatal(err)
	}
	if d := os.TempDir(); filepath.Dir(d) != tmp || !strings.HasPrefix(filepath.Base(d), "files-recovery-") {
		t.Fatal(d)
	}
	clean()
	if left, _ := filepath.Glob(tmp + "/*"); len(left) != 1 || filepath.Base(left[0]) != running {
		t.Fatal(left)
	}
}

func TestSettings(t *testing.T) {
	file := filepath.Join(t.TempDir(), "new", "settings.json")
	s := LoadSettings(file)
	if s.Window.Width != DefaultWidth || s.Window.Height != DefaultHeight {
		t.Fatalf("%+v", s.Window)
	}
	if err := s.Update(func(s *Settings) {
		s.Window = Window{Width: 10, Height: 800, Maximised: true}
		s.UI["view"] = json.RawMessage(`"list"`)
	}); err != nil {
		t.Fatal(err)
	}
	s = LoadSettings(file)
	if s.Window != (Window{Width: MinWidth, Height: 800, Maximised: true}) || string(s.UI["view"]) != `"list"` {
		t.Fatalf("%+v %s", s.Window, s.UI)
	}
	os.WriteFile(file, []byte(`{"window":{"width":"broken`), 0o644)
	if s = LoadSettings(file); s.Window.Width != DefaultWidth || s.UI == nil {
		t.Fatal("a broken file must give the defaults")
	}
}

// fakeGUI answers as the desktop would.
type fakeGUI struct {
	files  []string
	png    []byte
	save   string // the answer of the save and folder dialogs
	asked  string // the name the save dialog proposed
	notice string
}

func (g *fakeGUI) Clipboard(context.Context) ([]string, []byte, error) { return g.files, g.png, nil }
func (g *fakeGUI) ChooseFiles(string) ([]string, error)                { return g.files, nil }
func (g *fakeGUI) ChooseFolder(string) (string, error)                 { return g.save, nil }
func (g *fakeGUI) SaveFile(_, name string) (string, error)             { g.asked = name; return g.save, nil }
func (g *fakeGUI) Notify(title, body string) error                     { g.notice = title + "|" + body; return nil }

type client struct {
	t *testing.T
	s *Server
}

func (c client) do(method, url, body string) (*http.Response, string) {
	c.t.Helper()
	w := httptest.NewRecorder()
	c.s.ServeHTTP(w, httptest.NewRequest(method, "wails://localhost"+url, strings.NewReader(body)))
	b, _ := io.ReadAll(w.Result().Body)
	return w.Result(), string(b)
}

func (c client) ok(method, url, body string, out any) {
	c.t.Helper()
	r, b := c.do(method, url, body)
	if r.StatusCode != 200 {
		c.t.Fatalf("%s %s: %d %s", method, url, r.StatusCode, b)
	}
	if out != nil {
		if err := json.Unmarshal([]byte(b), out); err != nil {
			c.t.Fatal(err, b)
		}
	}
}

func newServer(t *testing.T, gui Native) client {
	t.Helper()
	if !disk.Available() {
		t.Skip("debugfs/mke2fs not installed")
	}
	dir := t.TempDir()
	c := app.Config{Image: filepath.Join(dir, "data", "virtual-disk.img"), State: filepath.Join(dir, "data", "state.json"), SizeMB: 16}
	s := NewServer(c, LoadSettings(filepath.Join(dir, "settings.json")), gui)
	t.Cleanup(s.Close)
	return client{t, s}
}

func TestServer(t *testing.T) {
	c := newServer(t, &fakeGUI{})
	var st struct {
		Creating bool
		SizeMB   int
		Dir      string
		UI       map[string]any
	}
	c.ok("GET", "/api/desktop/startup", "", &st)
	if !st.Creating || st.SizeMB != 16 || st.Dir != filepath.Dir(c.s.cfg.Image) || st.UI == nil {
		t.Fatalf("%+v", st)
	}
	r, page := c.do("GET", "/", "")
	if r.StatusCode != 200 || !strings.Contains(page, "<title>") || !strings.Contains(r.Header.Get("Content-Security-Policy"), "default-src 'self'") {
		t.Fatal(r.Status, r.Header)
	}
	c.ok("GET", "/api/desktop/ready", "", nil)
	c.ok("GET", "/api/fs/list?path=/", "", nil)

	c.ok("PUT", "/api/desktop/settings/view", `"list"`, nil)
	c.ok("GET", "/api/desktop/startup", "", &st)
	if st.UI["view"] != "list" {
		t.Fatal(st.UI)
	}
}

// The page may upload only what the user chose, dropped or pasted.
func TestUploadOffered(t *testing.T) {
	host := t.TempDir()
	a := filepath.Join(host, "a.txt")
	os.WriteFile(a, []byte("from the computer"), 0o644)
	gui := &fakeGUI{files: []string{a, host, filepath.Join(host, "gone")}}
	c := newServer(t, gui)

	if r, _ := c.do("POST", "/api/desktop/upload", `{"id":0,"dir":"/Documents"}`); r.StatusCode != 400 {
		t.Fatal("nothing was offered yet:", r.Status)
	}
	var o Offer
	c.ok("POST", "/api/desktop/paste", "{}", &o)
	if len(o.Files) != 1 || o.Skipped != 2 || o.Files[0].Name != "a.txt" || o.Files[0].Size != 17 {
		t.Fatalf("%+v", o)
	}
	var up struct{ Path string }
	c.ok("POST", "/api/desktop/upload", `{"id":0,"dir":"/Documents","name":"a.txt"}`, &up)
	if _, b := c.do("GET", "/api/fs/raw?path="+up.Path, ""); up.Path != "/Documents/a.txt" || b != "from the computer" {
		t.Fatal(up, b)
	}

	t.Setenv("TMPDIR", t.TempDir())
	png := []byte("\x89PNG\r\n\x1a\n…")
	gui.files, gui.png = nil, png
	c.ok("POST", "/api/desktop/paste", "{}", &o)
	if len(o.Files) != 1 || o.Files[0].Name != "" {
		t.Fatalf("%+v", o)
	}
	c.ok("POST", "/api/desktop/upload", `{"id":1,"dir":"/Pictures","name":"Pasted image.png"}`, &up)
	if _, b := c.do("GET", "/api/fs/raw?path=/Pictures/Pasted%20image.png", ""); !bytes.Equal([]byte(b), png) {
		t.Fatalf("%q", b)
	}
}

// A disk that cannot be opened must give its error, not hang or crash.
func TestServerBroken(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "lab.img") // refused
	s := NewServer(app.Config{Image: img, State: app.StatePath(img), SizeMB: 16}, LoadSettings(filepath.Join(dir, "s.json")), &fakeGUI{})
	defer s.Close()
	c := client{t, s}
	for _, u := range []string{"/api/desktop/ready", "/api/fs/list?path=/"} {
		if r, b := c.do("GET", u, ""); r.StatusCode < 400 || !strings.Contains(b, "error") {
			t.Fatal(u, r.Status, b)
		}
	}
}

func (c client) put(dir, name, text string) {
	c.t.Helper()
	if _, err := c.s.app.Files.Create(dir, name, strings.NewReader(text)); err != nil {
		c.t.Fatal(err)
	}
}

func TestSave(t *testing.T) {
	gui := &fakeGUI{}
	c := newServer(t, gui)
	c.ok("GET", "/api/desktop/ready", "", nil)
	c.put("/Documents", "a.txt", "one")
	c.put("/Music", "a.txt", "two")
	one := `{"sources":[{"kind":"fs","path":"/Documents/a.txt"}]}`
	both := `{"sources":[{"kind":"fs","path":"/Documents/a.txt"},{"kind":"fs","path":"/Music/a.txt"}]}`
	var r struct{ Paths []string }

	c.ok("POST", "/api/desktop/save", one, &r) // cancelled
	if len(r.Paths) != 0 || gui.asked != "a.txt" {
		t.Fatal(r, gui.asked)
	}
	down := t.TempDir()
	gui.save = filepath.Join(down, "b.txt")
	os.WriteFile(gui.save, []byte("the user agreed to replace this"), 0o644)
	c.ok("POST", "/api/desktop/save", one, &r)
	if b, _ := os.ReadFile(gui.save); len(r.Paths) != 1 || string(b) != "one" {
		t.Fatal(r, string(b))
	}
	gui.save = down
	c.ok("POST", "/api/desktop/save", both, &r)
	a, _ := os.ReadFile(filepath.Join(down, "a.txt"))
	b, _ := os.ReadFile(filepath.Join(down, "a (2).txt"))
	if string(a) != "one" || string(b) != "two" {
		t.Fatalf("%v %q %q", r, a, b)
	}
	if left, _ := filepath.Glob(down + "/.files-recovery-save-*"); len(left) > 0 {
		t.Fatal("left behind:", left)
	}

	// the disk itself is never overwritten, not even through a link
	link := filepath.Join(down, "link")
	if err := os.Symlink(c.s.cfg.Image, link); err != nil {
		t.Fatal(err)
	}
	before, _ := disk.UUID(c.s.cfg.Image)
	for _, p := range []string{c.s.cfg.Image, c.s.cfg.State, link} {
		gui.save = p
		if resp, body := c.do("POST", "/api/desktop/save", one); resp.StatusCode != 400 {
			t.Fatal(p, resp.Status, body)
		}
	}
	if after, _ := disk.UUID(c.s.cfg.Image); after != before {
		t.Fatal("the disk image was changed")
	}
}

func TestOpenWith(t *testing.T) {
	bin, out := t.TempDir(), filepath.Join(t.TempDir(), "opened")
	os.WriteFile(filepath.Join(bin, "xdg-open"), []byte("#!/bin/sh\ncase \"$1\" in *.none) exit 3;; esac\n{ stat -c %a \"$1\"; cat \"$1\"; } > "+out+"\n"), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("TMPDIR", t.TempDir())
	c := newServer(t, &fakeGUI{})
	c.ok("GET", "/api/desktop/ready", "", nil)
	c.put("/Documents", "my file.txt", "text")
	c.put("/Documents", "x.none", "text")
	c.ok("POST", "/api/desktop/open", `{"source":{"kind":"fs","path":"/Documents/my file.txt"}}`, nil)
	if b, _ := os.ReadFile(out); string(b) != "400\ntext" {
		t.Fatalf("%q", b)
	}
	if r, b := c.do("POST", "/api/desktop/open", `{"source":{"kind":"fs","path":"/Documents/x.none"}}`); r.StatusCode < 400 || !strings.Contains(b, "no application") {
		t.Fatal(r.Status, b)
	}
}

func TestResetAndScanEvents(t *testing.T) {
	c := newServer(t, &fakeGUI{})
	c.ok("GET", "/api/desktop/ready", "", nil)
	c.put("/Documents", "gone.txt", "text")
	c.ok("POST", "/api/fs/delete", `{"paths":["/Documents/gone.txt"]}`, nil)
	var scan struct{ ScanID string }
	if r, b := c.do("POST", "/api/recover/scan", `{"type":"all"}`); r.StatusCode != 202 || json.Unmarshal([]byte(b), &scan) != nil {
		t.Fatal(r.Status, b)
	}
	names := []string{}
	if err := c.s.ScanEvents(context.Background(), scan.ScanID, func(e ScanEvent) error {
		names = append(names, e.Name)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if names[0] != "stage" || names[len(names)-1] != "done" || !strings.Contains(strings.Join(names, " "), "found") {
		t.Fatal(names)
	}

	before, _ := disk.UUID(c.s.cfg.Image)
	c.ok("POST", "/api/desktop/reset", "{}", nil)
	if after, _ := disk.UUID(c.s.cfg.Image); after == before {
		t.Fatal("not a new disk")
	}
	if _, b := c.do("GET", "/api/fs/list?path=/Documents", ""); strings.TrimSpace(b) != "[]" {
		t.Fatal(b)
	}
	if err := c.s.ScanEvents(context.Background(), scan.ScanID, nil); err == nil {
		t.Fatal("a scan of the old disk must be gone")
	}
}

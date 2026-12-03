package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"recovery-lab/internal/disk"
	"recovery-lab/internal/recovery"
	"recovery-lab/internal/vfs"
)

type app struct {
	t   *testing.T
	srv *httptest.Server
}

// newApp creates a 32 MB disk the way main does (skeleton + seed folder)
// and serves it with httptest.
func newApp(t *testing.T, seed map[string][]byte) *app {
	t.Helper()
	if !disk.Available() {
		t.Skip("debugfs/mke2fs not installed")
	}
	tmp := t.TempDir()
	c := config{image: filepath.Join(tmp, "disk", "web.img"), sizeMB: 32}
	if seed != nil {
		c.seed = filepath.Join(tmp, "seed")
		os.Mkdir(c.seed, 0o755)
		for name, data := range seed {
			os.WriteFile(filepath.Join(c.seed, name), data, 0o644)
		}
	}
	if err := prepareDisk(c); err != nil {
		t.Fatal(err)
	}
	f, err := vfs.Open(c.image, statePath(c.image))
	if err != nil {
		t.Fatal(err)
	}
	rec := recovery.New(f)
	t.Cleanup(rec.Close)
	// loopback=true, as in production: httptest listens on 127.0.0.1
	srv := httptest.NewServer(newServer(f, rec, 8<<20, true).handler())
	t.Cleanup(srv.Close)
	return &app{t, srv}
}

// call sends a request and decodes the JSON answer into out (if not nil).
func (a *app) call(method, path string, body any, out any) int {
	a.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, a.srv.URL+path, rd)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			a.t.Fatalf("%s %s: %d %s: %v", method, path, resp.StatusCode, data, err)
		}
	}
	return resp.StatusCode
}

// ok calls and fails the test unless the status is 200.
func (a *app) ok(method, path string, body any, out any) {
	a.t.Helper()
	var raw json.RawMessage
	if st := a.call(method, path, body, &raw); st != 200 {
		a.t.Fatalf("%s %s = %d %s", method, path, st, raw)
	}
	if out != nil {
		json.Unmarshal(raw, out)
	}
}

// apiErr expects an error response with the given status and code.
func (a *app) apiErr(method, path string, body any, status int, code string) {
	a.t.Helper()
	var e struct{ Error, Code string }
	if st := a.call(method, path, body, &e); st != status || e.Code != code || e.Error == "" {
		a.t.Fatalf("%s %s = %d %+v, want %d %s", method, path, st, e, status, code)
	}
}

func (a *app) upload(dir string, files map[string][]byte) []string {
	a.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for name, data := range files {
		w, _ := mw.CreateFormFile("files", name)
		w.Write(data)
	}
	mw.Close()
	resp, err := http.Post(a.srv.URL+"/api/fs/upload?path="+url.QueryEscape(dir), mw.FormDataContentType(), &buf)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct{ Paths []string }
	json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != 200 {
		a.t.Fatalf("upload = %d", resp.StatusCode)
	}
	return out.Paths
}

func (a *app) get(path string, hdr ...string) (*http.Response, []byte) {
	a.t.Helper()
	req, _ := http.NewRequest("GET", a.srv.URL+path, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func q(p string) string { return url.QueryEscape(p) }

func jpeg(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	copy(b, []byte{0xFF, 0xD8, 0xFF, 0xE0})
	copy(b[n-2:], []byte{0xFF, 0xD9})
	return b
}

type entry struct {
	Name, Path, Type, Mime string
	IsDir                  bool
	Size                   int64
	Inode                  uint32
	ChildCount             int
	Starred                bool
	SHA256                 string
}

// TestEndToEnd follows the section 14 curl script, then the paste sources.
// scan starts a scan and returns its results for typ.
func (a *app) scan(typ string) recovery.Result {
	a.t.Helper()
	var started struct{ ScanID string }
	if st := a.call("POST", "/api/recover/scan", map[string]string{"type": typ}, &started); st != http.StatusAccepted {
		a.t.Fatalf("scan = %d, want 202", st)
	}
	var res recovery.Result
	a.ok("GET", "/api/recover/scan/"+started.ScanID+"/results?type="+typ, nil, &res)
	return res
}

func TestEndToEnd(t *testing.T) {
	a := newApp(t, map[string][]byte{"notes.txt": []byte("seeded notes"), "tune.mp3": []byte("ID3 fake")})

	var d vfs.DiskInfo
	a.ok("GET", "/api/disk", nil, &d)
	if d.Total != 32<<20 || d.Free <= 0 || d.Used != d.Total-d.Free || len(d.UUID) != 36 {
		t.Fatalf("disk = %+v", d)
	}
	var home []entry
	a.ok("GET", "/api/fs/list?path=/", nil, &home)
	var names []string
	for _, e := range home {
		names = append(names, e.Name)
	}
	if strings.Join(names, ",") != "Desktop,Documents,Downloads,Music,Pictures,Public,Templates,Videos" {
		t.Fatalf("home = %v", names)
	}
	for _, e := range home {
		if (e.Name == "Documents" || e.Name == "Music") && e.ChildCount != 1 {
			t.Errorf("seed: %s has %d items, want 1", e.Name, e.ChildCount)
		}
	}

	photo := jpeg(30000)
	if p := a.upload("/Pictures", map[string][]byte{"vacation.jpg": photo}); p[0] != "/Pictures/vacation.jpg" {
		t.Fatalf("upload = %v", p)
	}
	var trashed struct{ IDs []string }
	a.ok("POST", "/api/fs/trash", `{"paths":["/Pictures/vacation.jpg"]}`, &trashed)
	var tl []struct{ ID, OrigName, Dir, Type string }
	a.ok("GET", "/api/trash", nil, &tl)
	if len(tl) != 1 || tl[0].OrigName != "vacation.jpg" || tl[0].Type != "image" {
		t.Fatalf("trash = %+v", tl)
	}
	resp, body := a.get("/api/trash/raw?id=" + tl[0].ID)
	if resp.StatusCode != 200 || !bytes.Equal(body, photo) || resp.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("trash raw = %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	a.ok("POST", "/api/trash/empty", nil, nil)

	var types []struct {
		Key   string
		Count int
	}
	a.ok("GET", "/api/recover/types", nil, &types)
	counts := map[string]int{}
	for _, c := range types {
		counts[c.Key] = c.Count
	}
	if counts["image"] != 1 || counts["all"] != 1 || len(types) != 10 {
		t.Fatalf("types = %v", types)
	}
	scan := a.scan("image")
	if len(scan.Items) != 1 || scan.Items[0].Name != "vacation.jpg" || scan.Items[0].Status != "identical" {
		t.Fatalf("scan = %+v", scan)
	}
	it := scan.Items[0]
	resp, body = a.get(fmt.Sprintf("/api/recover/%s/%s/raw", scan.ScanID, it.ID))
	if resp.StatusCode != 200 || !bytes.Equal(body, photo) {
		t.Fatalf("recover raw = %d", resp.StatusCode)
	}
	var info struct{ OriginalPath, Status, Method, Reason string }
	a.ok("GET", fmt.Sprintf("/api/recover/%s/%s/info", scan.ScanID, it.ID), nil, &info)
	if info.OriginalPath != "/Pictures/vacation.jpg" || info.Method != "inode" || !strings.HasPrefix(info.Reason, "Byte-identical") {
		t.Fatalf("recover info = %+v", info)
	}

	var restored struct{ Paths []string }
	a.ok("POST", "/api/recover/restore", map[string]any{"scanId": scan.ScanID, "ids": []string{it.ID}, "to": "original"}, &restored)
	if restored.Paths[0] != "/Pictures/vacation.jpg" {
		t.Fatalf("restore = %v", restored)
	}
	_, back := a.get("/api/fs/raw?path=" + q("/Pictures/vacation.jpg"))
	if sha256.Sum256(back) != sha256.Sum256(photo) {
		t.Fatal("restored bytes differ")
	}
	// the scan is now stale
	a.apiErr("POST", "/api/recover/restore", map[string]any{"scanId": scan.ScanID, "ids": []string{it.ID}}, 409, "stale_scan")
	a.apiErr("GET", fmt.Sprintf("/api/recover/%s/%s/raw", scan.ScanID, it.ID), nil, 409, "stale_scan")

	var fi entry
	a.ok("GET", "/api/fs/info?path="+q("/Pictures/vacation.jpg"), nil, &fi)
	if fi.SHA256 != fmt.Sprintf("%x", sha256.Sum256(photo)) || fi.Inode == 0 || fi.Mime != "image/jpeg" {
		t.Fatalf("info = %+v", fi)
	}

	// paste with a recovered source and a trash source, in one call
	doc := []byte("%PDF-1.4 report " + strings.Repeat("x", 5000))
	// (upload both first: a write after a delete usually reuses the deleted inode)
	a.upload("/Documents", map[string][]byte{"report.pdf": doc})
	a.upload("/Music", map[string][]byte{"song.mp3": []byte("ID3 song")})
	a.ok("POST", "/api/fs/delete", `{"paths":["/Documents/report.pdf"]}`, nil)
	a.ok("POST", "/api/fs/trash", `{"paths":["/Music/song.mp3"]}`, &trashed)
	scan = a.scan("pdf")
	if len(scan.Items) != 1 {
		t.Fatalf("pdf scan = %+v", scan.Items)
	}
	var pr struct {
		Done []struct {
			Source apiSource
			Path   string
		}
		Conflicts []any
	}
	a.ok("POST", "/api/fs/paste", map[string]any{"dest": "/Desktop", "op": "copy", "sources": []apiSource{
		{Kind: "recovered", ScanID: scan.ScanID, ID: scan.Items[0].ID}, {Kind: "trash", ID: trashed.IDs[0]}}}, &pr)
	if len(pr.Done) != 2 || pr.Done[0].Path != "/Desktop/report.pdf" || pr.Done[0].Source.Kind != "recovered" ||
		pr.Done[1].Path != "/Desktop/song.mp3" || pr.Done[1].Source.ID != trashed.IDs[0] {
		t.Fatalf("paste = %+v", pr)
	}
	if _, b := a.get("/api/fs/raw?path=" + q("/Desktop/report.pdf")); !bytes.Equal(b, doc) {
		t.Fatal("pasted recovered pdf differs")
	}

	// copy, (copy) naming and conflicts through the same endpoint
	a.ok("POST", "/api/fs/paste", `{"dest":"/Desktop","op":"copy","sources":[{"kind":"fs","path":"/Desktop/report.pdf"}]}`, &pr)
	if pr.Done[0].Path != "/Desktop/report (copy).pdf" {
		t.Fatalf("copy name = %+v", pr)
	}
	a.ok("POST", "/api/fs/paste", `{"dest":"/Desktop","op":"copy","sources":[{"kind":"fs","path":"/Documents/notes.txt"}]}`, nil)
	a.ok("POST", "/api/fs/paste", `{"dest":"/Desktop","op":"copy","sources":[{"kind":"fs","path":"/Documents/notes.txt"}],"onConflict":"ask"}`, &pr)
	if len(pr.Conflicts) != 1 || len(pr.Done) != 0 {
		t.Fatalf("ask = %+v", pr)
	}

	// recent / starred / search
	a.ok("POST", "/api/fs/star", `{"path":"/Desktop/report.pdf","starred":true}`, nil)
	var es []entry
	a.ok("GET", "/api/fs/starred", nil, &es)
	if len(es) != 1 || es[0].Path != "/Desktop/report.pdf" {
		t.Fatalf("starred = %+v", es)
	}
	a.ok("GET", "/api/fs/search?q=REPORT", nil, &es)
	if len(es) != 2 {
		t.Fatalf("search = %+v", es)
	}
	a.ok("GET", "/api/fs/recent", nil, &es)
	if len(es) == 0 || es[0].Path != "/Desktop/notes.txt" {
		t.Fatalf("recent = %+v", es)
	}
}

func TestFileOpsAndErrors(t *testing.T) {
	a := newApp(t, nil)
	var p struct{ Path string }
	a.ok("POST", "/api/fs/mkdir", `{"path":"/Documents","name":"Holiday 2026"}`, &p)
	if p.Path != "/Documents/Holiday 2026" {
		t.Fatalf("mkdir = %+v", p)
	}
	a.apiErr("POST", "/api/fs/mkdir", `{"path":"/Documents","name":"Holiday 2026"}`, 409, "exists")
	a.apiErr("POST", "/api/fs/mkdir", `{"path":"/Documents","name":"bad\nname"}`, 400, "invalid_name")
	a.apiErr("POST", "/api/fs/mkdir", `{"path":"/Documents/../x","name":"a"}`, 400, "invalid_path")
	a.apiErr("GET", "/api/fs/list?path=/Nope", nil, 404, "not_found")
	a.apiErr("POST", "/api/fs/mkdir", `{not json`, 400, "invalid")
	a.apiErr("POST", "/api/fs/paste", `{"dest":"/Documents/Holiday 2026","op":"cut","sources":[{"kind":"fs","path":"/Documents"}]}`, 400, "into_itself")
	a.apiErr("POST", "/api/fs/paste", `{"dest":"/Documents","op":"move","sources":[]}`, 400, "invalid")
	a.apiErr("POST", "/api/recover/scan", `{"type":"bogus"}`, 400, "invalid")

	// new file, text save, rename
	a.ok("POST", "/api/fs/newfile", `{"path":"/Documents","name":"Untitled Document.txt"}`, &p)
	a.ok("PUT", "/api/fs/content?path="+q(p.Path), "hello", nil)
	if _, b := a.get("/api/fs/raw?path=" + q(p.Path)); string(b) != "hello" {
		t.Fatalf("saved = %q", b)
	}
	a.apiErr("PUT", "/api/fs/content?path="+q(p.Path), strings.Repeat("x", maxText+1), 413, "too_large")
	a.ok("POST", "/api/fs/rename", map[string]string{"path": p.Path, "newName": "notes.txt"}, &p)
	if p.Path != "/Documents/notes.txt" {
		t.Fatalf("rename = %+v", p)
	}

	// trash a child, then its folder: restoring the child asks for the parent
	a.upload("/Documents/Holiday 2026", map[string][]byte{"a.jpg": jpeg(2000)})
	var t1, t2 struct{ IDs []string }
	a.ok("POST", "/api/fs/trash", `{"paths":["/Documents/Holiday 2026/a.jpg"]}`, &t1)
	a.ok("POST", "/api/fs/trash", `{"paths":["/Documents/Holiday 2026"]}`, &t2)
	a.apiErr("POST", "/api/trash/restore", map[string]any{"ids": t1.IDs}, 409, "parent_trashed")
	var r struct{ Paths []string }
	a.ok("POST", "/api/trash/restore", map[string]any{"ids": t1.IDs, "parents": true}, &r)
	if r.Paths[0] != "/Documents/Holiday 2026/a.jpg" {
		t.Fatalf("restore with parents = %+v", r)
	}
	a.ok("POST", "/api/fs/trash", `{"paths":["/Documents/notes.txt"]}`, &t1)
	a.ok("POST", "/api/trash/delete", map[string]any{"ids": t1.IDs}, nil)
	var tl []any
	a.ok("GET", "/api/trash", nil, &tl)
	if len(tl) != 0 {
		t.Fatalf("trash = %v", tl)
	}

	// static frontend
	if resp, b := a.get("/"); resp.StatusCode != 200 || !bytes.Contains(b, []byte("<title>Files</title>")) {
		t.Fatalf("index = %d", resp.StatusCode)
	}
}

// TestSecurity: stored files never run in the page, and other sites cannot
// drive the API.
func TestSecurity(t *testing.T) {
	a := newApp(t, nil)
	a.upload("/Downloads", map[string][]byte{
		"evil.html": []byte("<script>alert(1)</script>"),
		"evil.svg":  []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`),
		"ok.jpg":    jpeg(5000),
		"été.txt":   []byte("bonjour"),
	})
	for name, want := range map[string]struct{ ct, disp string }{
		"evil.html": {"application/octet-stream", "attachment"},
		"evil.svg":  {"application/octet-stream", "attachment"},
		"ok.jpg":    {"image/jpeg", "inline"},
		"été.txt":   {"text/plain; charset=utf-8", "inline"},
	} {
		resp, _ := a.get("/api/fs/raw?path=" + q("/Downloads/"+name))
		h := resp.Header
		if h.Get("Content-Type") != want.ct || !strings.HasPrefix(h.Get("Content-Disposition"), want.disp+"; filename*=UTF-8''") ||
			h.Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(h.Get("Content-Security-Policy"), "sandbox;") {
			t.Errorf("%s: %d %v", name, resp.StatusCode, h)
		}
	}
	resp, _ := a.get("/api/fs/raw?path=" + q("/Downloads/été.txt"))
	if cd := resp.Header.Get("Content-Disposition"); cd != "inline; filename*=UTF-8''%C3%A9t%C3%A9.txt" {
		t.Errorf("disposition = %q", cd)
	}
	if resp, _ := a.get("/api/fs/raw?path=" + q("/Downloads/ok.jpg") + "&download=1"); !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Error("download=1 must be an attachment")
	}
	// Range works (video seeking)
	if resp, b := a.get("/api/fs/raw?path="+q("/Downloads/ok.jpg"), "Range", "bytes=0-3"); resp.StatusCode != 206 || !bytes.Equal(b, []byte{0xFF, 0xD8, 0xFF, 0xE0}) {
		t.Errorf("range = %d %x", resp.StatusCode, b)
	}

	// CSRF: a write from another origin is refused; same origin and no origin (curl) pass
	for origin, want := range map[string]int{"http://evil.example": 403, "null": 403, a.srv.URL: 200, "": 200} {
		req, _ := http.NewRequest("POST", a.srv.URL+"/api/fs/star", strings.NewReader(`{"path":"/Downloads/ok.jpg","starred":true}`))
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("Origin %q: %d, want %d", origin, resp.StatusCode, want)
		}
	}
	// DNS rebinding: a foreign Host header is refused
	req, _ := http.NewRequest("GET", a.srv.URL+"/api/disk", nil)
	req.Host = "evil.example:8080"
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 403 {
		t.Errorf("foreign Host: %v %v", resp.StatusCode, err)
	}
	// upload limit
	big := map[string][]byte{"big.bin": make([]byte, 9<<20)}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	w, _ := mw.CreateFormFile("files", "big.bin")
	w.Write(big["big.bin"])
	mw.Close()
	resp, err := http.Post(a.srv.URL+"/api/fs/upload?path=/Downloads", mw.FormDataContentType(), &buf)
	if err != nil || resp.StatusCode != 413 {
		t.Errorf("upload over the limit: %v %v", resp.StatusCode, err)
	}
}

func TestPrepareDisk(t *testing.T) {
	if !disk.Available() {
		t.Skip("debugfs/mke2fs not installed")
	}
	if err := prepareDisk(config{image: filepath.Join(t.TempDir(), "lab.img"), sizeMB: 16}); err == nil {
		t.Fatal("lab.img must be refused")
	}
	tmp := t.TempDir()
	c := config{image: filepath.Join(tmp, "web.img"), sizeMB: 16}
	if err := prepareDisk(c); err != nil {
		t.Fatal(err)
	}
	uuid1, _ := disk.UUID(c.image)
	if err := prepareDisk(c); err != nil { // existing image: kept
		t.Fatal(err)
	}
	if u, _ := disk.UUID(c.image); u != uuid1 {
		t.Fatal("an existing image must not be recreated")
	}
	os.WriteFile(statePath(c.image), []byte("{}"), 0o644)
	c.reset = true
	if err := prepareDisk(c); err != nil {
		t.Fatal(err)
	}
	if u, _ := disk.UUID(c.image); u == uuid1 {
		t.Fatal("--reset must create a fresh image")
	}
	if _, err := os.Stat(statePath(c.image)); !os.IsNotExist(err) {
		t.Fatal("--reset must delete the state file")
	}
	if statePath("disk/web.img") != "disk/web-state.json" {
		t.Fatal(statePath("disk/web.img"))
	}
	for name, want := range map[string]string{"a.jpg": "Pictures", "b.mp3": "Music", "c.mp4": "Videos",
		"d.pdf": "Documents", "e.xlsx": "Documents", "f.tar.gz": "Downloads", "g.go": "Downloads"} {
		if got := seedFolder(name); got != want {
			t.Errorf("seedFolder(%s) = %s, want %s", name, got, want)
		}
	}
}

// sse reads an event stream to its end and returns "event data" lines.
func (a *app) sse(id, lastEventID string) []string {
	a.t.Helper()
	req, _ := http.NewRequest("GET", a.srv.URL+"/api/recover/scan/"+id+"/events", nil)
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); resp.StatusCode != 200 || ct != "text/event-stream" {
		a.t.Fatalf("events = %d %s", resp.StatusCode, ct)
	}
	body, _ := io.ReadAll(resp.Body)
	var out []string
	for _, block := range strings.Split(strings.TrimSpace(string(body)), "\n\n") {
		var ev, data string
		for _, l := range strings.Split(block, "\n") {
			if v, ok := strings.CutPrefix(l, "event: "); ok {
				ev = v
			} else if v, ok := strings.CutPrefix(l, "data: "); ok {
				data = v
			}
		}
		out = append(out, ev+" "+data)
	}
	return out
}

func TestScanStream(t *testing.T) {
	a := newApp(t, nil)
	a.upload("/Pictures", map[string][]byte{"cat.jpg": jpeg(300000)})
	a.upload("/Documents", map[string][]byte{"doc.pdf": []byte("%PDF-1.4 text %%EOF")})
	a.ok("POST", "/api/fs/delete", `{"paths":["/Pictures/cat.jpg","/Documents/doc.pdf"]}`, nil)

	var st struct {
		ScanID string
		Cached bool
	}
	if code := a.call("POST", "/api/recover/scan", `{"type":"image","deep":true}`, &st); code != 202 || st.Cached {
		t.Fatalf("scan = %d %+v", code, st)
	}
	first := a.sse(st.ScanID, "")
	var order []string
	found, verified := 0, 0
	for _, l := range first {
		ev, data, _ := strings.Cut(l, " ")
		var m struct {
			Stage  string
			Found  *struct{ Name, Type, FoundIn string }
			Verify *struct{ Status string }
		}
		if err := json.Unmarshal([]byte(data), &m); err != nil {
			t.Fatalf("%s: %v", l, err)
		}
		switch ev {
		case "stage":
			order = append(order, m.Stage)
		case "found":
			found++
			if verified > 0 || m.Found.Name == "" {
				t.Errorf("found after verify, or without a name: %s", data)
			}
		case "verify":
			verified++
		}
	}
	if strings.Join(order, " ") != "open inodes extents journal carve verify" || !strings.HasPrefix(first[len(first)-1], "done ") {
		t.Fatalf("stages %v, last %s", order, first[len(first)-1])
	}
	if found < 2 || found != verified {
		t.Fatalf("%d found, %d verified", found, verified)
	}

	// a second subscriber, and a replay of the cached scan, get the same sequence
	if code := a.call("POST", "/api/recover/scan", `{"type":"pdf","deep":true}`, &st); code != 202 || !st.Cached {
		t.Fatalf("second scan = %d %+v, want the cached one", code, st)
	}
	if again := a.sse(st.ScanID, ""); strings.Join(again, "\n") != strings.Join(first, "\n") {
		t.Fatal("the replay differs from the first stream")
	}
	if rest := a.sse(st.ScanID, "2"); strings.Join(rest, "\n") != strings.Join(first[3:], "\n") {
		t.Fatal("Last-Event-ID must resume after that event")
	}

	var res recovery.Result
	a.ok("GET", "/api/recover/scan/"+st.ScanID+"/results?type=image", nil, &res)
	if len(res.Items) != 1 || res.Items[0].Evidence == nil || len(res.Items[0].Evidence.Cells) == 0 {
		t.Fatalf("results = %+v", res.Items)
	}
	a.ok("POST", "/api/recover/scan/"+st.ScanID+"/cancel", nil, nil) // finished: stays usable
	a.ok("GET", "/api/recover/scan/"+st.ScanID+"/results", nil, &res)

	var m recovery.DiskMap
	a.ok("GET", "/api/recover/diskmap?cells=100", nil, &m)
	if len(m.Cells) == 0 || len(m.Cells) > 100 || m.TotalBlocks != 8192 {
		t.Fatalf("diskmap = %+v", m)
	}
	a.apiErr("GET", "/api/recover/diskmap?cells=x", nil, 400, "invalid")
	a.apiErr("GET", "/api/recover/scan/"+st.ScanID+"/results?type=x", nil, 400, "invalid")

	// a write makes the scan stale
	a.upload("/Desktop", map[string][]byte{"new.txt": []byte("x")})
	a.apiErr("GET", "/api/recover/scan/"+st.ScanID+"/results", nil, 409, "stale_scan")
	a.apiErr("GET", "/api/recover/scan/s_nope/events", nil, 409, "stale_scan")
	a.apiErr("POST", "/api/recover/scan/s_nope/cancel", nil, 409, "stale_scan")
}

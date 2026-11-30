package main

import (
	"errors"
	"io"
	"net/http"
	"path"

	"recovery-lab/internal/recovery"
	"recovery-lab/internal/vfs"
)

// maxText is the limit for PUT /api/fs/content (the text editor).
const maxText = 2 << 20

func (s *server) routes(mux *http.ServeMux) {
	// files
	mux.HandleFunc("GET /api/disk", s.getDisk)
	mux.HandleFunc("GET /api/fs/list", s.list)
	mux.HandleFunc("POST /api/fs/mkdir", s.mkdir)
	mux.HandleFunc("POST /api/fs/upload", s.upload)
	mux.HandleFunc("POST /api/fs/newfile", s.newFile)
	mux.HandleFunc("PUT /api/fs/content", s.saveText)
	mux.HandleFunc("GET /api/fs/raw", s.raw)
	mux.HandleFunc("GET /api/fs/info", s.info)
	mux.HandleFunc("POST /api/fs/rename", s.rename)
	mux.HandleFunc("POST /api/fs/paste", s.paste)
	mux.HandleFunc("POST /api/fs/trash", s.trash)
	mux.HandleFunc("POST /api/fs/delete", s.deletePaths)
	mux.HandleFunc("POST /api/fs/star", s.star)
	mux.HandleFunc("GET /api/fs/recent", s.entries(func(r *http.Request) ([]vfs.Entry, error) { return s.fs.Recent() }))
	mux.HandleFunc("GET /api/fs/starred", s.entries(func(r *http.Request) ([]vfs.Entry, error) { return s.fs.Starred() }))
	mux.HandleFunc("GET /api/fs/search", s.entries(func(r *http.Request) ([]vfs.Entry, error) {
		root := r.URL.Query().Get("path")
		if root == "" {
			root = "/"
		}
		return s.fs.Search(root, r.URL.Query().Get("q"))
	}))
	// trash
	mux.HandleFunc("GET /api/trash", s.trashList)
	mux.HandleFunc("GET /api/trash/raw", s.trashRaw)
	mux.HandleFunc("POST /api/trash/restore", s.trashRestore)
	mux.HandleFunc("POST /api/trash/delete", s.trashDelete)
	mux.HandleFunc("POST /api/trash/empty", s.trashEmpty)
	// recover
	mux.HandleFunc("GET /api/recover/types", s.recoverTypes)
	mux.HandleFunc("POST /api/recover/scan", s.recoverScan)
	mux.HandleFunc("GET /api/recover/{scanId}/{id}/raw", s.recoverRaw)
	mux.HandleFunc("GET /api/recover/{scanId}/{id}/info", s.recoverInfo)
	mux.HandleFunc("POST /api/recover/restore", s.recoverRestore)
}

var ok = map[string]bool{"ok": true}

// item is a vfs entry plus its MIME type, as the UI gets it.
type item struct {
	vfs.Entry
	Mime string `json:"mime"`
}

func withMime(es []vfs.Entry) []item {
	out := make([]item, len(es))
	for i, e := range es {
		out[i] = item{e, mimeOf(e.Name, e.IsDir)}
	}
	return out
}

func (s *server) entries(get func(*http.Request) ([]vfs.Entry, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		es, err := get(r)
		if err != nil {
			writeErr(w, r, err, nil)
			return
		}
		writeJSON(w, withMime(es))
	}
}

func (s *server) getDisk(w http.ResponseWriter, r *http.Request) {
	d, err := s.fs.Disk()
	if err != nil {
		writeErr(w, r, err, nil)
		return
	}
	writeJSON(w, d)
}

func (s *server) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	es, err := s.fs.List(q.Get("path"), q.Get("hidden") == "1")
	if err != nil {
		writeErr(w, r, err, nil)
		return
	}
	writeJSON(w, withMime(es))
}

type pathName struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

func (s *server) mkdir(w http.ResponseWriter, r *http.Request) {
	var req pathName
	if err := decode(w, r, &req); err != nil {
		writeErr(w, r, err, nil)
		return
	}
	p, err := s.fs.Mkdir(req.Path, req.Name)
	if err != nil {
		writeErr(w, r, err, nil)
		return
	}
	writeJSON(w, map[string]string{"path": p})
}

func (s *server) newFile(w http.ResponseWriter, r *http.Request) {
	var req pathName
	if err := decode(w, r, &req); err != nil {
		writeErr(w, r, err, nil)
		return
	}
	p, err := s.fs.NewFile(req.Path, req.Name)
	if err != nil {
		writeErr(w, r, err, nil)
		return
	}
	writeJSON(w, map[string]string{"path": p})
}

// upload streams every multipart part named "files" into ?path=. Taken
// names become "name (2).ext". On an error the paths stored so far are returned too.
func (s *server) upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, s.maxUpload)
	dir := r.URL.Query().Get("path")
	paths := []string{}
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, r, badRequest("expected multipart/form-data: %v", err), nil)
		return
	}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			writeErr(w, r, err, map[string]any{"paths": paths})
			return
		}
		if part.FormName() != "files" || part.FileName() == "" {
			continue
		}
		p, err := s.fs.Upload(dir, part.FileName(), part)
		if err != nil {
			writeErr(w, r, err, map[string]any{"paths": paths})
			return
		}
		paths = append(paths, p)
	}
	if len(paths) == 0 {
		writeErr(w, r, badRequest(`no files in the "files" field`), nil)
		return
	}
	writeJSON(w, map[string]any{"paths": paths})
}

func (s *server) saveText(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxText))
	if err != nil {
		writeErr(w, r, err, nil)
		return
	}
	if err := s.fs.SaveText(p, data); err != nil {
		writeErr(w, r, err, nil)
		return
	}
	writeJSON(w, map[string]string{"path": p})
}

func (s *server) raw(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	s.serveDumped(w, r, func(host string) (string, error) { return path.Base(p), s.fs.Dump(p, host) })
}

func (s *server) info(w http.ResponseWriter, r *http.Request) {
	in, err := s.fs.Info(r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, r, err, nil)
		return
	}
	writeJSON(w, struct {
		vfs.Info
		Mime string `json:"mime"`
	}{in, mimeOf(in.Name, in.IsDir)})
}

func (s *server) rename(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path    string `json:"path"`
		NewName string `json:"newName"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, r, err, nil)
		return
	}
	p, err := s.fs.Rename(req.Path, req.NewName)
	if err != nil {
		writeErr(w, r, err, nil)
		return
	}
	writeJSON(w, map[string]string{"path": p})
}

type pathsReq struct {
	Paths []string `json:"paths"`
}

func (s *server) trash(w http.ResponseWriter, r *http.Request) {
	var req pathsReq
	if err := decode(w, r, &req); err != nil {
		writeErr(w, r, err, nil)
		return
	}
	ids, err := s.fs.Trash(req.Paths)
	if err != nil {
		writeErr(w, r, err, map[string]any{"ids": ids})
		return
	}
	writeJSON(w, map[string]any{"ids": ids})
}

func (s *server) deletePaths(w http.ResponseWriter, r *http.Request) {
	var req pathsReq
	if err := decode(w, r, &req); err != nil {
		writeErr(w, r, err, nil)
		return
	}
	if err := s.fs.Delete(req.Paths); err != nil {
		writeErr(w, r, err, nil)
		return
	}
	writeJSON(w, ok)
}

func (s *server) star(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path    string `json:"path"`
		Starred bool   `json:"starred"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, r, err, nil)
		return
	}
	if err := s.fs.Star(req.Path, req.Starred); err != nil {
		writeErr(w, r, err, nil)
		return
	}
	writeJSON(w, ok)
}

// ---------------------------------------------------------------- paste

// apiSource is a paste source as the browser sends it.
type apiSource struct {
	Kind   string `json:"kind"` // fs | trash | recovered
	Path   string `json:"path,omitempty"`
	ScanID string `json:"scanId,omitempty"`
	ID     string `json:"id,omitempty"`
}

type apiDone struct {
	Source apiSource `json:"source"`
	Path   string    `json:"path"`
}

type apiConflict struct {
	Source apiSource `json:"source"`
	Name   string    `json:"name"`
	IsDir  bool      `json:"isDir"`
}

// paste is the one endpoint behind Ctrl+V, Paste Into Folder, Move to…,
// Copy to… and every drop. Recovered sources are copied out of their scan
// first and pasted as host files.
func (s *server) paste(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dest       string      `json:"dest"`
		Op         string      `json:"op"`
		Sources    []apiSource `json:"sources"`
		OnConflict vfs.Policy  `json:"onConflict"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, r, err, nil)
		return
	}
	if req.Op != "copy" && req.Op != "cut" {
		writeErr(w, r, badRequest(`op must be "copy" or "cut"`), nil)
		return
	}
	srcs := make([]vfs.Source, len(req.Sources))
	byHost := map[string]apiSource{}
	recovered := map[string][]int{} // scanId → indexes into srcs
	for i, a := range req.Sources {
		switch a.Kind {
		case vfs.KindFS:
			srcs[i] = vfs.Source{Kind: vfs.KindFS, Path: a.Path}
		case vfs.KindTrash:
			srcs[i] = vfs.Source{Kind: vfs.KindTrash, ID: a.ID}
		case "recovered":
			recovered[a.ScanID] = append(recovered[a.ScanID], i)
		default:
			writeErr(w, r, badRequest("unknown source kind %q", a.Kind), nil)
			return
		}
	}
	for scanID, idx := range recovered {
		ids := make([]string, len(idx))
		for j, i := range idx {
			ids[j] = req.Sources[i].ID
		}
		hs, cleanup, err := s.rec.Sources(scanID, ids)
		defer cleanup()
		if err != nil {
			writeErr(w, r, err, nil)
			return
		}
		for j, i := range idx {
			srcs[i] = hs[j]
			byHost[hs[j].HostPath] = req.Sources[i]
		}
	}
	back := func(v vfs.Source) apiSource {
		switch v.Kind {
		case vfs.KindHost:
			return byHost[v.HostPath]
		case vfs.KindTrash:
			return apiSource{Kind: v.Kind, ID: v.ID}
		}
		return apiSource{Kind: v.Kind, Path: v.Path}
	}

	res, err := s.fs.Paste(req.Dest, req.Op == "cut", srcs, req.OnConflict)
	out := map[string]any{}
	done := []apiDone{}
	for _, d := range res.Done {
		done = append(done, apiDone{back(d.Source), d.Path})
	}
	conflicts := []apiConflict{}
	for _, c := range res.Conflicts {
		conflicts = append(conflicts, apiConflict{back(c.Source), c.Name, c.IsDir})
	}
	skipped := []apiSource{}
	for _, k := range res.Skipped {
		skipped = append(skipped, back(k))
	}
	out["done"], out["conflicts"], out["skipped"] = done, conflicts, skipped
	if err != nil {
		writeErr(w, r, err, out)
		return
	}
	writeJSON(w, out)
}

// ---------------------------------------------------------------- trash

func (s *server) trashList(w http.ResponseWriter, r *http.Request) {
	type trashItem struct {
		vfs.TrashRecord
		Type string `json:"type"`
		Mime string `json:"mime"`
	}
	out := []trashItem{}
	for _, t := range s.fs.TrashList() {
		out = append(out, trashItem{t, vfs.TypeOf(t.OrigName, t.IsDir), mimeOf(t.OrigName, t.IsDir)})
	}
	writeJSON(w, out)
}

func (s *server) trashRaw(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	s.serveDumped(w, r, func(host string) (string, error) {
		rec, err := s.fs.DumpTrash(id, host)
		return rec.OrigName, err
	})
}

type idsReq struct {
	IDs     []string `json:"ids"`
	Parents bool     `json:"parents"` // "Restore the folder too?" answered yes
}

func (s *server) trashRestore(w http.ResponseWriter, r *http.Request) {
	var req idsReq
	if err := decode(w, r, &req); err != nil {
		writeErr(w, r, err, nil)
		return
	}
	paths, err := s.fs.Restore(req.IDs, req.Parents)
	if err != nil {
		writeErr(w, r, err, map[string]any{"paths": paths})
		return
	}
	writeJSON(w, map[string]any{"paths": paths})
}

func (s *server) trashDelete(w http.ResponseWriter, r *http.Request) {
	var req idsReq
	if err := decode(w, r, &req); err != nil {
		writeErr(w, r, err, nil)
		return
	}
	if err := s.fs.DeleteTrash(req.IDs); err != nil {
		writeErr(w, r, err, nil)
		return
	}
	writeJSON(w, ok)
}

func (s *server) trashEmpty(w http.ResponseWriter, r *http.Request) {
	if err := s.fs.EmptyTrash(); err != nil {
		writeErr(w, r, err, nil)
		return
	}
	writeJSON(w, ok)
}

// -------------------------------------------------------------- recover

func (s *server) recoverTypes(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	counts, err := s.rec.TypeCounts(q.Get("deep") == "1", q.Get("showExisting") == "1")
	if err != nil {
		writeErr(w, r, err, nil)
		return
	}
	writeJSON(w, counts)
}

func (s *server) recoverScan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Type         string `json:"type"`
		Deep         bool   `json:"deep"`
		ShowExisting bool   `json:"showExisting"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, r, err, nil)
		return
	}
	if req.Type == "" {
		req.Type = "all"
	}
	res, err := s.rec.Scan(req.Type, req.Deep, req.ShowExisting)
	if err != nil {
		writeErr(w, r, err, nil)
		return
	}
	writeJSON(w, res)
}

func (s *server) recoverRaw(w http.ResponseWriter, r *http.Request) {
	f, it, err := s.rec.Open(r.PathValue("scanId"), r.PathValue("id"))
	if err != nil {
		writeErr(w, r, err, nil)
		return
	}
	defer f.Close()
	serveFile(w, r, it.Name, f, r.URL.Query().Get("download") == "1")
}

// statusReason is the tooltip text for each status emblem.
var statusReason = map[string]string{
	recovery.Identical: "Byte-identical: its SHA-256 matches the file that was deleted.",
	recovery.Damaged:   "Damaged: the file was deleted, but some of its blocks were reused by newer files, so the content differs.",
	recovery.Unknown:   "Unknown: there is no record of this file being deleted here, so the content cannot be checked.",
}

func (s *server) recoverInfo(w http.ResponseWriter, r *http.Request) {
	it, err := s.rec.Item(r.PathValue("scanId"), r.PathValue("id"))
	if err != nil {
		writeErr(w, r, err, nil)
		return
	}
	writeJSON(w, struct {
		recovery.Item
		Mime   string `json:"mime"`
		Reason string `json:"reason"`
		Note   string `json:"note"`
	}{it, mimeOf(it.Name, false), statusReason[it.Status],
		"Deleted files with identical content are shown once."})
}

func (s *server) recoverRestore(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ScanID string   `json:"scanId"`
		IDs    []string `json:"ids"`
		To     string   `json:"to"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, r, err, nil)
		return
	}
	if req.To == "" {
		req.To = "original"
	}
	paths, err := s.rec.Restore(req.ScanID, req.IDs, req.To)
	if err != nil {
		writeErr(w, r, err, map[string]any{"paths": paths})
		return
	}
	writeJSON(w, map[string]any{"paths": paths})
}

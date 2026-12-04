package httpapi

import (
	"errors"
	"io"
	"net/http"

	"recovery-lab/internal/app"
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
	mux.HandleFunc("GET /api/fs/recent", s.entries(func(r *http.Request) ([]vfs.Entry, error) { return s.Files.Recent() }))
	mux.HandleFunc("GET /api/fs/starred", s.entries(func(r *http.Request) ([]vfs.Entry, error) { return s.Files.Starred() }))
	mux.HandleFunc("GET /api/fs/search", s.entries(func(r *http.Request) ([]vfs.Entry, error) {
		root := r.URL.Query().Get("path")
		if root == "" {
			root = "/"
		}
		return s.Files.Search(root, r.URL.Query().Get("q"))
	}))
	// trash
	mux.HandleFunc("GET /api/trash", s.trashList)
	mux.HandleFunc("GET /api/trash/raw", s.trashRaw)
	mux.HandleFunc("POST /api/trash/restore", s.trashRestore)
	mux.HandleFunc("POST /api/trash/delete", s.trashDelete)
	mux.HandleFunc("POST /api/trash/empty", s.trashEmpty)
	// recover
	mux.HandleFunc("GET /api/recover/sources", s.recoverSources)
	mux.HandleFunc("GET /api/recover/types", s.recoverTypes)
	mux.HandleFunc("GET /api/recover/diskmap", s.recoverDiskMap)
	mux.HandleFunc("POST /api/recover/scan", s.recoverScan)
	mux.HandleFunc("GET /api/recover/scan/{id}/events", s.recoverEvents)
	mux.HandleFunc("POST /api/recover/scan/{id}/cancel", s.recoverCancel)
	mux.HandleFunc("GET /api/recover/scan/{id}/results", s.recoverResults)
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
			WriteErr(w, r, err, nil)
			return
		}
		WriteJSON(w, withMime(es))
	}
}

func (s *server) getDisk(w http.ResponseWriter, r *http.Request) {
	d, err := s.Disk.Info()
	if err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	WriteJSON(w, d)
}

func (s *server) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	es, err := s.Files.List(q.Get("path"), q.Get("hidden") == "1")
	if err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	WriteJSON(w, withMime(es))
}

type pathName struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

func (s *server) mkdir(w http.ResponseWriter, r *http.Request) {
	var req pathName
	if err := Decode(w, r, &req); err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	p, err := s.Files.Mkdir(req.Path, req.Name)
	if err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	WriteJSON(w, map[string]string{"path": p})
}

func (s *server) newFile(w http.ResponseWriter, r *http.Request) {
	var req pathName
	if err := Decode(w, r, &req); err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	p, err := s.Files.NewFile(req.Path, req.Name)
	if err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	WriteJSON(w, map[string]string{"path": p})
}

// upload streams every multipart part named "files" into ?path=. Taken
// names become "name (2).ext". On an error the paths stored so far are returned too.
func (s *server) upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, s.maxUpload)
	dir := r.URL.Query().Get("path")
	paths := []string{}
	mr, err := r.MultipartReader()
	if err != nil {
		WriteErr(w, r, app.BadRequest("expected multipart/form-data: %v", err), nil)
		return
	}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			WriteErr(w, r, err, map[string]any{"paths": paths})
			return
		}
		if part.FormName() != "files" || part.FileName() == "" {
			continue
		}
		p, err := s.Files.Create(dir, part.FileName(), part)
		if err != nil {
			WriteErr(w, r, err, map[string]any{"paths": paths})
			return
		}
		paths = append(paths, p)
	}
	if len(paths) == 0 {
		WriteErr(w, r, app.BadRequest(`no files in the "files" field`), nil)
		return
	}
	WriteJSON(w, map[string]any{"paths": paths})
}

func (s *server) saveText(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxText))
	if err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	if err := s.Files.SaveText(p, data); err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	WriteJSON(w, map[string]string{"path": p})
}

func (s *server) raw(w http.ResponseWriter, r *http.Request) {
	f, name, err := s.Files.Open(r.URL.Query().Get("path"))
	serveOpened(w, r, f, name, err)
}

func (s *server) info(w http.ResponseWriter, r *http.Request) {
	in, err := s.Files.Stat(r.URL.Query().Get("path"))
	if err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	WriteJSON(w, struct {
		vfs.Info
		Mime string `json:"mime"`
	}{in, mimeOf(in.Name, in.IsDir)})
}

func (s *server) rename(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path    string `json:"path"`
		NewName string `json:"newName"`
	}
	if err := Decode(w, r, &req); err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	p, err := s.Files.Rename(req.Path, req.NewName)
	if err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	WriteJSON(w, map[string]string{"path": p})
}

type pathsReq struct {
	Paths []string `json:"paths"`
}

func (s *server) trash(w http.ResponseWriter, r *http.Request) {
	var req pathsReq
	if err := Decode(w, r, &req); err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	ids, err := s.Files.Trash(req.Paths)
	if err != nil {
		WriteErr(w, r, err, map[string]any{"ids": ids})
		return
	}
	WriteJSON(w, map[string]any{"ids": ids})
}

func (s *server) deletePaths(w http.ResponseWriter, r *http.Request) {
	var req pathsReq
	if err := Decode(w, r, &req); err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	if err := s.Files.DeletePermanently(req.Paths); err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	WriteJSON(w, ok)
}

func (s *server) star(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path    string `json:"path"`
		Starred bool   `json:"starred"`
	}
	if err := Decode(w, r, &req); err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	if err := s.Files.Star(req.Path, req.Starred); err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	WriteJSON(w, ok)
}

// ---------------------------------------------------------------- paste

func (s *server) paste(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dest       string       `json:"dest"`
		Op         string       `json:"op"`
		Sources    []app.Source `json:"sources"`
		OnConflict vfs.Policy   `json:"onConflict"`
	}
	if err := Decode(w, r, &req); err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	if req.Op != "copy" && req.Op != "cut" {
		WriteErr(w, r, app.BadRequest(`op must be "copy" or "cut"`), nil)
		return
	}
	res, err := s.Files.Paste(req.Dest, req.Op == "cut", req.Sources, req.OnConflict)
	if err != nil {
		WriteErr(w, r, err, map[string]any{"done": res.Done, "conflicts": res.Conflicts, "skipped": res.Skipped})
		return
	}
	WriteJSON(w, res)
}

// ---------------------------------------------------------------- trash

func (s *server) trashList(w http.ResponseWriter, r *http.Request) {
	type trashItem struct {
		vfs.TrashRecord
		Type string `json:"type"`
		Mime string `json:"mime"`
	}
	out := []trashItem{}
	for _, t := range s.Trash.List() {
		out = append(out, trashItem{t, vfs.TypeOf(t.OrigName, t.IsDir), mimeOf(t.OrigName, t.IsDir)})
	}
	WriteJSON(w, out)
}

func (s *server) trashRaw(w http.ResponseWriter, r *http.Request) {
	f, name, err := s.Trash.Open(r.URL.Query().Get("id"))
	serveOpened(w, r, f, name, err)
}

type idsReq struct {
	IDs     []string `json:"ids"`
	Parents bool     `json:"parents"` // "Restore the folder too?" answered yes
}

func (s *server) trashRestore(w http.ResponseWriter, r *http.Request) {
	var req idsReq
	if err := Decode(w, r, &req); err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	paths, err := s.Trash.Restore(req.IDs, req.Parents)
	if err != nil {
		WriteErr(w, r, err, map[string]any{"paths": paths})
		return
	}
	WriteJSON(w, map[string]any{"paths": paths})
}

func (s *server) trashDelete(w http.ResponseWriter, r *http.Request) {
	var req idsReq
	if err := Decode(w, r, &req); err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	if err := s.Trash.Delete(req.IDs); err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	WriteJSON(w, ok)
}

func (s *server) trashEmpty(w http.ResponseWriter, r *http.Request) {
	if err := s.Trash.Empty(); err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	WriteJSON(w, ok)
}

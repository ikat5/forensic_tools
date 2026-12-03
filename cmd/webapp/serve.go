package main

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"

	"recovery-lab/internal/recovery"
	"recovery-lab/internal/vfs"
)

//go:embed web
var webFiles embed.FS

type server struct {
	fs        *vfs.FS
	rec       *recovery.Recovery
	maxUpload int64 // bytes per upload request
	loopback  bool  // listening on loopback only: also reject foreign Host headers
}

func newServer(f *vfs.FS, rec *recovery.Recovery, maxUpload int64, loopback bool) *server {
	return &server{fs: f, rec: rec, maxUpload: maxUpload, loopback: loopback}
}

// handler returns the whole app: the API, the embedded frontend, and the
// request guard around both.
func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	s.routes(mux)
	web, err := fs.Sub(webFiles, "web")
	if err != nil {
		panic(err) // the embed path is fixed at build time
	}
	mux.Handle("GET /", http.FileServerFS(web))
	return s.guard(mux)
}

// guard sends nosniff everywhere and blocks requests a web page on another
// site could make: a write with a foreign Origin (CSRF against localhost),
// or any request whose Host is not loopback (DNS rebinding).
func (s *server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if s.loopback && !loopbackHost(r.Host) {
			writeJSONStatus(w, http.StatusForbidden, apiError{"this server only answers on localhost", "forbidden"})
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if o := r.Header.Get("Origin"); o != "" {
				if u, err := url.Parse(o); err != nil || u.Host != r.Host {
					writeJSONStatus(w, http.StatusForbidden, apiError{"cross-site request refused", "forbidden"})
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func loopbackHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	host = strings.Trim(host, "[]")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// ---------------------------------------------------------------- JSON

type apiError struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

// errBadRequest marks malformed requests (bad JSON, missing fields).
var errBadRequest = errors.New("bad request")

func badRequest(format string, a ...any) error {
	return fmt.Errorf("%w: %s", errBadRequest, fmt.Sprintf(format, a...))
}

// errorCode maps an error to its HTTP status and API code.
func errorCode(err error) (int, string) {
	var tooBig *http.MaxBytesError
	switch {
	case errors.Is(err, recovery.ErrStaleScan):
		return http.StatusConflict, "stale_scan"
	case errors.Is(err, recovery.ErrCancelled):
		return http.StatusConflict, "cancelled"
	case errors.Is(err, vfs.ErrNotFound):
		return http.StatusNotFound, "not_found"
	case errors.Is(err, vfs.ErrExists):
		return http.StatusConflict, "exists"
	case errors.Is(err, vfs.ErrNoSpace):
		return http.StatusInsufficientStorage, "no_space"
	case errors.Is(err, vfs.ErrInvalidName):
		return http.StatusBadRequest, "invalid_name"
	case errors.Is(err, vfs.ErrInvalidPath):
		return http.StatusBadRequest, "invalid_path"
	case errors.Is(err, vfs.ErrIntoItself):
		return http.StatusBadRequest, "into_itself"
	case errors.Is(err, vfs.ErrParentTrashed):
		return http.StatusConflict, "parent_trashed"
	case errors.Is(err, vfs.ErrNotEmpty):
		return http.StatusConflict, "not_empty"
	case errors.Is(err, vfs.ErrNotDir):
		return http.StatusBadRequest, "not_a_folder"
	case errors.Is(err, vfs.ErrIsDir):
		return http.StatusBadRequest, "is_a_folder"
	case errors.As(err, &tooBig):
		return http.StatusRequestEntityTooLarge, "too_large"
	case errors.Is(err, vfs.ErrInvalidArg), errors.Is(err, recovery.ErrUnknownType), errors.Is(err, errBadRequest):
		return http.StatusBadRequest, "invalid"
	}
	return http.StatusInternalServerError, "internal"
}

func writeJSONStatus(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeJSON(w http.ResponseWriter, v any) { writeJSONStatus(w, http.StatusOK, v) }

// writeErr sends {error, code} (plus extra fields, e.g. what a partial
// paste did) with the matching status.
func writeErr(w http.ResponseWriter, r *http.Request, err error, extra map[string]any) {
	status, code := errorCode(err)
	if status == http.StatusInternalServerError {
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
	}
	body := map[string]any{"error": err.Error(), "code": code}
	for k, v := range extra {
		body[k] = v
	}
	writeJSONStatus(w, status, body)
}

// decode reads a JSON body of at most 1 MB. Any Content-Type is accepted
// (curl -d sends form encoding); the Origin check in guard covers CSRF.
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return err
		}
		return badRequest("body is not valid JSON: %v", err)
	}
	return nil
}

// ---------------------------------------------------------- raw files

// inlineTypes are the only types shown in the browser. Everything else,
// SVG and HTML included, is a download, so stored files never run as code.
var inlineTypes = map[string]string{
	"png": "image/png", "jpg": "image/jpeg", "jpeg": "image/jpeg", "gif": "image/gif",
	"webp": "image/webp", "bmp": "image/bmp", "pdf": "application/pdf",
	"txt": "text/plain; charset=utf-8", "md": "text/plain; charset=utf-8", "csv": "text/plain; charset=utf-8",
	"log": "text/plain; charset=utf-8",
	"mp3": "audio/mpeg", "wav": "audio/wav", "ogg": "audio/ogg", "flac": "audio/flac", "m4a": "audio/mp4",
	"mp4": "video/mp4", "webm": "video/webm", "mkv": "video/x-matroska", "mov": "video/quicktime",
}

// displayTypes add MIME types the UI shows for files that are never served inline.
var displayTypes = map[string]string{
	"doc": "application/msword", "xls": "application/vnd.ms-excel", "ppt": "application/vnd.ms-powerpoint",
	"docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	"xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	"pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	"odt":  "application/vnd.oasis.opendocument.text", "ods": "application/vnd.oasis.opendocument.spreadsheet",
	"odp": "application/vnd.oasis.opendocument.presentation", "rtf": "application/rtf",
	"zip": "application/zip", "tar": "application/x-tar", "gz": "application/gzip", "7z": "application/x-7z-compressed",
	"rar": "application/vnd.rar", "bz2": "application/x-bzip2", "xz": "application/x-xz",
	"svg": "image/svg+xml", "html": "text/html", "json": "application/json", "avi": "video/x-msvideo",
}

// mimeOf is the MIME type the UI shows; it never decides how a file is served.
func mimeOf(name string, isDir bool) string {
	if isDir {
		return "inode/directory"
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	if t, ok := inlineTypes[ext]; ok {
		return strings.TrimSuffix(t, "; charset=utf-8")
	}
	if t, ok := displayTypes[ext]; ok {
		return t
	}
	return "application/octet-stream"
}

// serveFile sends f with the stored-XSS defences of MASTER_PROMPT 12.
// http.ServeContent handles Range (video seeking) and If-Modified-Since.
func serveFile(w http.ResponseWriter, r *http.Request, name string, f *os.File, download bool) {
	st, err := f.Stat()
	if err != nil {
		writeErr(w, r, err, nil)
		return
	}
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src 'self'; media-src 'self'")
	ct, inline := inlineTypes[strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))]
	disp := "inline"
	if !inline {
		ct = "application/octet-stream"
	}
	if download || !inline {
		disp = "attachment"
	}
	h.Set("Content-Type", ct)
	h.Set("Content-Disposition", disp+"; filename*=UTF-8''"+url.PathEscape(name))
	http.ServeContent(w, r, "", st.ModTime(), f)
}

// serveDumped copies an image file to a temp file with dump (which returns
// the file name to serve it under), then serves it.
// shortcut: every request (each video Range request too) dumps the whole file again;
// cache dumps by inode + generation if large media gets slow.
func (s *server) serveDumped(w http.ResponseWriter, r *http.Request, dump func(host string) (name string, err error)) {
	tmp, err := os.CreateTemp("", "recovery-lab-raw-*")
	if err != nil {
		writeErr(w, r, err, nil)
		return
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	name, err := dump(tmp.Name())
	if err != nil {
		writeErr(w, r, err, nil)
		return
	}
	f, err := os.Open(tmp.Name())
	if err != nil {
		writeErr(w, r, err, nil)
		return
	}
	defer f.Close()
	serveFile(w, r, name, f, r.URL.Query().Get("download") == "1")
}

// Package httpapi serves the JSON API and the user interface over
// http.Handler: inside the desktop window (no port) and from the developer web server.
package httpapi

import (
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"

	"recovery-lab/frontend"
	"recovery-lab/internal/app"
	"recovery-lab/internal/recovery"
	"recovery-lab/internal/vfs"
)

type server struct {
	*app.App
	maxUpload int64 // bytes per upload request
}

// New returns the whole app: the API, the embedded frontend, and the request
// guard around both. maxUpload is in bytes per request. loopback is for a
// server that listens on loopback only.
func New(a *app.App, maxUpload int64, loopback bool) http.Handler {
	s := &server{a, maxUpload}
	mux := http.NewServeMux()
	s.routes(mux)
	mux.Handle("GET /", http.FileServerFS(frontend.FS))
	return Guard(mux, loopback)
}

// Guard sends nosniff everywhere and blocks requests a web page on another
// site could make: a write with a foreign Origin (CSRF against localhost),
// or, with loopback, any request whose Host is not loopback (DNS rebinding).
func Guard(next http.Handler, loopback bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if loopback && !loopbackHost(r.Host) {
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
	case errors.Is(err, vfs.ErrInvalidArg), errors.Is(err, recovery.ErrUnknownType), errors.As(err, new(app.BadRequestError)):
		return http.StatusBadRequest, "invalid"
	}
	return http.StatusInternalServerError, "internal"
}

func writeJSONStatus(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// WriteJSON sends v with status 200.
func WriteJSON(w http.ResponseWriter, v any) { writeJSONStatus(w, http.StatusOK, v) }

// WriteErr sends {error, code} (plus extra fields, e.g. what a partial
// paste did) with the matching status.
func WriteErr(w http.ResponseWriter, r *http.Request, err error, extra map[string]any) {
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

// Decode reads a JSON body of at most 1 MB. Any Content-Type is accepted
// (curl -d sends form encoding); the Origin check in Guard covers CSRF.
func Decode(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return err
		}
		return app.BadRequest("body is not valid JSON: %v", err)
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
		WriteErr(w, r, err, nil)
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

// serveOpened serves a file that a service opened (or the error it gave).
func serveOpened(w http.ResponseWriter, r *http.Request, f *os.File, name string, err error) {
	if err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	defer f.Close()
	serveFile(w, r, name, f, r.URL.Query().Get("download") == "1")
}

package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"recovery-lab/frontend"
	"recovery-lab/internal/app"
	"recovery-lab/internal/httpapi"
)

// maxUpload is the limit for one request. It only concerns pasted images:
// chosen and dropped files are read from their real paths.
const maxUpload = 200 << 20

// Server answers the requests of the window, in the process: there is no
// port. It opens the virtual disk in the background, so the window is there
// while a first start creates the disk; API requests wait for it.
type Server struct {
	cfg      app.Config
	settings *Settings
	gui      Native
	native   *http.ServeMux // /api/desktop/…

	mu      sync.Mutex
	offered []string // files of the computer that the page may upload, by ID

	ready    chan struct{} // closed when the fields below are set
	creating bool          // this start creates the disk
	app      *app.App
	api      http.Handler
	err      error

	closeOnce sync.Once
}

// NewServer starts opening the disk of cfg and returns at once.
func NewServer(cfg app.Config, settings *Settings, gui Native) *Server {
	_, err := os.Stat(cfg.Image)
	s := &Server{cfg: cfg, settings: settings, gui: gui, native: http.NewServeMux(), ready: make(chan struct{}),
		creating: cfg.Reset || errors.Is(err, fs.ErrNotExist)}
	s.native.HandleFunc("GET /api/desktop/startup", s.startup)
	s.native.HandleFunc("GET /api/desktop/ready", s.waitReady)
	s.native.HandleFunc("PUT /api/desktop/settings/{key}", s.setSetting)
	s.native.HandleFunc("POST /api/desktop/paste", s.paste)
	s.native.HandleFunc("POST /api/desktop/upload", s.upload)
	go s.open()
	return s
}

func (s *Server) open() {
	defer close(s.ready)
	if s.err = app.Prepare(s.cfg); s.err != nil {
		return
	}
	if s.app, s.err = app.Open(s.cfg); s.err == nil {
		s.api = httpapi.New(s.app, maxUpload, false)
	}
}

// Close ends running scans. It waits for a disk that is still being created.
func (s *Server) Close() {
	s.closeOnce.Do(func() {
		<-s.ready
		if s.app != nil {
			s.app.Close()
		}
	})
}

// csp allows only the app's own files. A file name that got into the page as
// HTML could otherwise run code next to the native functions.
const csp = "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' blob: data:; media-src 'self' blob:; " +
	"frame-src 'self' blob:; object-src 'none'; base-uri 'none'; form-action 'none'"

// ServeHTTP serves the user interface at once, and the API once the disk is open.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasPrefix(r.URL.Path, "/api/desktop/"):
		httpapi.Guard(s.native, false).ServeHTTP(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/"):
		if err := s.wait(r.Context()); err != nil {
			httpapi.WriteErr(w, r, err, nil)
			return
		}
		s.api.ServeHTTP(w, r)
	default:
		w.Header().Set("Content-Security-Policy", csp)
		http.FileServerFS(frontend.FS).ServeHTTP(w, r)
	}
}

// wait returns when the disk is open, or why it is not.
func (s *Server) wait(ctx context.Context) error {
	select {
	case <-s.ready:
		return s.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// startup tells the window what it needs before the first view: whether the
// disk is being created now, and what the user interface stored.
func (s *Server) startup(w http.ResponseWriter, r *http.Request) {
	ui, err := s.settings.ui()
	if err != nil {
		httpapi.WriteErr(w, r, err, nil)
		return
	}
	httpapi.WriteJSON(w, map[string]any{"creating": s.creating, "sizeMB": s.cfg.SizeMB,
		"dir": filepath.Dir(s.cfg.Image), "wayland": Wayland(), "ui": json.RawMessage(ui)})
}

func (s *Server) waitReady(w http.ResponseWriter, r *http.Request) {
	if err := s.wait(r.Context()); err != nil {
		httpapi.WriteErr(w, r, err, nil)
		return
	}
	httpapi.WriteJSON(w, map[string]bool{"ok": true})
}

// setSetting stores one value of the user interface.
func (s *Server) setSetting(w http.ResponseWriter, r *http.Request) {
	var v json.RawMessage
	err := httpapi.Decode(w, r, &v)
	if err == nil {
		err = s.settings.Update(func(x *Settings) { x.UI[r.PathValue("key")] = v })
	}
	if err != nil {
		httpapi.WriteErr(w, r, err, nil)
		return
	}
	httpapi.WriteJSON(w, map[string]bool{"ok": true})
}

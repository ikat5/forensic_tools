package desktop

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"recovery-lab/internal/app"
	"recovery-lab/internal/httpapi"
)

// Native is what the server asks of the desktop.
type Native interface {
	// Clipboard returns the files or the image (PNG) that another program copied.
	Clipboard(ctx context.Context) (files []string, png []byte, err error)
}

// Offered is a file of the computer that the user chose, dropped or pasted.
// The page can upload it by its ID. It cannot name any other file.
type Offered struct {
	ID   int    `json:"id"`
	Name string `json:"name"` // "" for an image that has no name yet
	Size int64  `json:"size"`
}

// Offer is an answer to the page: the files it may upload, and how many of
// the chosen things it cannot, because they are folders or cannot be read.
type Offer struct {
	Files   []Offered `json:"files"`
	Skipped int       `json:"skipped"`
}

// Offer lets the page upload paths.
func (s *Server) Offer(paths []string) Offer {
	o := Offer{Files: []Offered{}}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() {
			o.Skipped++
			continue
		}
		s.offered = append(s.offered, p)
		o.Files = append(o.Files, Offered{ID: len(s.offered) - 1, Name: filepath.Base(p), Size: st.Size()})
	}
	return o
}

// paste offers what is on the clipboard of the desktop.
func (s *Server) paste(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	files, png, err := s.gui.Clipboard(ctx)
	if err == nil && len(png) > 0 {
		var f *os.File
		if f, err = os.CreateTemp("", "pasted-*.png"); err == nil {
			_, err = f.Write(png)
			f.Close()
			files = []string{f.Name()}
		}
	}
	if err != nil {
		httpapi.WriteErr(w, r, err, nil)
		return
	}
	o := s.Offer(files)
	if len(png) > 0 && len(o.Files) == 1 {
		o.Files[0].Name = ""
	}
	httpapi.WriteJSON(w, o)
}

// upload copies an offered file into a folder of the disk.
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID   int    `json:"id"`
		Dir  string `json:"dir"`
		Name string `json:"name"`
	}
	if err := httpapi.Decode(w, r, &req); err != nil {
		httpapi.WriteErr(w, r, err, nil)
		return
	}
	p, err := s.uploadOffered(r.Context(), req.ID, req.Dir, req.Name)
	if err != nil {
		httpapi.WriteErr(w, r, err, nil)
		return
	}
	httpapi.WriteJSON(w, map[string]string{"path": p})
}

func (s *Server) uploadOffered(ctx context.Context, id int, dir, name string) (string, error) {
	if err := s.wait(ctx); err != nil {
		return "", err
	}
	s.mu.Lock()
	var host string
	if id >= 0 && id < len(s.offered) {
		host = s.offered[id]
	}
	s.mu.Unlock()
	if host == "" {
		return "", app.BadRequest("no such file was chosen")
	}
	f, err := os.Open(host)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if name == "" {
		name = filepath.Base(host)
	}
	return s.app.Files.Upload(dir, name, f)
}

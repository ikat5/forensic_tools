package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"recovery-lab/internal/app"
	"recovery-lab/internal/httpapi"
	"recovery-lab/internal/recovery"
)

// Native is what the server asks of the desktop.
type Native interface {
	// Clipboard returns the files or the image (PNG) that another program copied.
	Clipboard(ctx context.Context) (files []string, png []byte, err error)
	// ChooseFiles, SaveFile and ChooseFolder show a file dialog. They return nothing if the user cancels.
	ChooseFiles(title string) ([]string, error)
	SaveFile(title, name string) (string, error)
	ChooseFolder(title string) (string, error)
	// Notify shows a notification, unless the user is looking at the window.
	Notify(title, body string) error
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
	o := s.Offer(files)
	if len(png) > 0 && len(o.Files) == 1 {
		o.Files[0].Name = ""
	}
	answer(w, r, o, err)
}

// pick offers the files that the user chooses in a dialog.
func (s *Server) pick(w http.ResponseWriter, r *http.Request) {
	files, err := s.gui.ChooseFiles("Upload Files")
	answer(w, r, s.Offer(files), err)
}

// upload copies an offered file into a folder of the disk.
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID   int    `json:"id"`
		Dir  string `json:"dir"`
		Name string `json:"name"`
	}
	var p string
	err := httpapi.Decode(w, r, &req)
	if err == nil {
		err = s.withDisk(r.Context(), func(a *app.App) (err error) {
			p, err = s.uploadOffered(a, req.ID, req.Dir, req.Name)
			return err
		})
	}
	answer(w, r, map[string]string{"path": p}, err)
}

func (s *Server) uploadOffered(a *app.App, id int, dir, name string) (string, error) {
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
	return a.Files.Upload(dir, name, f)
}

// save copies files of the disk (or recovered ones) to the computer. One file
// gets a save dialog, several go into a folder under free names.
func (s *Server) save(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Sources []app.Source `json:"sources"`
	}
	paths := []string{}
	err := httpapi.Decode(w, r, &req)
	if err == nil && len(req.Sources) > 0 {
		err = s.withDisk(r.Context(), func(a *app.App) (err error) {
			paths, err = s.saveSources(a, req.Sources)
			return err
		})
	}
	answer(w, r, map[string]any{"paths": paths}, err)
}

func (s *Server) saveSources(a *app.App, sources []app.Source) (paths []string, err error) {
	paths = []string{}
	folder := ""
	if len(sources) > 1 {
		if folder, err = s.gui.ChooseFolder(fmt.Sprintf("Save %d Files To", len(sources))); err != nil || folder == "" {
			return paths, err
		}
	}
	for _, src := range sources {
		f, name, err := a.OpenSource(src)
		if err != nil {
			return paths, err
		}
		dst := ""
		if folder != "" {
			dst = freeName(folder, name)
		} else if dst, err = s.gui.SaveFile("Save to Computer", name); err != nil || dst == "" {
			f.Close()
			return paths, err
		}
		err = s.writeHost(dst, f)
		f.Close()
		if err != nil {
			return paths, err
		}
		paths = append(paths, dst)
	}
	return paths, nil
}

// freeName is folder/name, or "name (2).ext" and so on if that exists.
func freeName(folder, name string) string {
	p := filepath.Join(folder, name)
	ext := filepath.Ext(name)
	for i := 2; ; i++ {
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			return p
		}
		p = filepath.Join(folder, fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), i, ext))
	}
}

// writeHost writes dst on the computer. The file appears there complete or not at all.
func (s *Server) writeHost(dst string, r io.Reader) error {
	if s.isDisk(dst) {
		return app.BadRequest("“%s” is the virtual disk of this app. Choose another file.", filepath.Base(dst))
	}
	f, err := os.CreateTemp(filepath.Dir(dst), ".files-recovery-save-*")
	if err != nil {
		return fmt.Errorf("cannot save in this folder: %w", err)
	}
	defer os.Remove(f.Name()) // after the rename there is nothing to remove
	_, err = io.Copy(f, r)
	if e := f.Chmod(0o644); err == nil {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), dst)
}

// isDisk reports whether path is the disk image or the state file, also through a link.
func (s *Server) isDisk(path string) bool {
	for _, own := range []string{s.cfg.Image, s.cfg.State} {
		if filepath.Clean(path) == filepath.Clean(own) {
			return true
		}
		a, err := os.Stat(path)
		if err != nil {
			continue
		}
		if b, err := os.Stat(own); err == nil && os.SameFile(a, b) {
			return true
		}
	}
	return false
}

// openWith opens a copy of a file with the default application of the computer.
func (s *Server) openWith(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source app.Source `json:"source"`
	}
	err := httpapi.Decode(w, r, &req)
	if err == nil {
		err = s.withDisk(r.Context(), func(a *app.App) error {
			f, name, err := a.OpenSource(req.Source)
			if err != nil {
				return err
			}
			defer f.Close()
			return openCopy(name, f)
		})
	}
	answer(w, r, map[string]bool{"ok": true}, err)
}

// openCopy writes a read-only copy into the temp folder (removed on quit) and opens it.
func openCopy(name string, r io.Reader) error {
	dir, err := os.MkdirTemp("", "open-*")
	if err != nil {
		return err
	}
	p := filepath.Join(dir, filepath.Base(name))
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o400)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	cmd := exec.Command("xdg-open", p)
	cmd.Env = append(os.Environ(), "TMPDIR="+userTemp) // our own folder is gone after quitting
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("cannot start xdg-open: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf("no application on this computer opens %q", name)
		}
	case <-time.After(3 * time.Second): // on some desktops xdg-open runs as long as the application
	}
	return nil
}

func (s *Server) notify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	err := httpapi.Decode(w, r, &req)
	if err == nil {
		err = s.gui.Notify(req.Title, req.Body)
	}
	answer(w, r, map[string]bool{"ok": true}, err)
}

// ScanEvent is one step of a scan, as the event stream of the web server has it.
type ScanEvent struct {
	Name string          `json:"name"`
	Data json.RawMessage `json:"data"`
}

// ScanEvents sends every event of a scan from the start, and returns at its end.
func (s *Server) ScanEvents(ctx context.Context, id string, send func(ScanEvent) error) error {
	var from func(int) ([]recovery.Event, bool, <-chan struct{})
	if err := s.withDisk(ctx, func(a *app.App) error {
		rec, err := a.Recover.Recording(id)
		if err == nil {
			from = rec.From
		}
		return err
	}); err != nil {
		return err
	}
	for next := 0; ; {
		events, closed, wait := from(next)
		for _, e := range events {
			if err := send(ScanEvent{e.Name, e.Data}); err != nil {
				return err
			}
		}
		next += len(events)
		if closed {
			return nil
		}
		select {
		case <-wait:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

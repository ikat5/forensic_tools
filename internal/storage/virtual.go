package storage

import (
	"io"
	"os"
	"path/filepath"
	"sync"

	"recovery-lab/internal/vfs"
)

// VirtualDisk is the Storage on an ext4 image, written with debugfs.
type VirtualDisk struct{ *vfs.FS }

func (v VirtualDisk) Stat(p string) (vfs.Info, error) { return v.Info(p) }
func (v VirtualDisk) Create(dir, name string, r io.Reader) (string, error) {
	return v.Upload(dir, name, r)
}
func (v VirtualDisk) Copy(srcs []vfs.Source, dstDir string, onConflict vfs.Policy) (vfs.PasteResult, error) {
	return v.Paste(dstDir, false, srcs, onConflict)
}
func (v VirtualDisk) Move(srcs []vfs.Source, dstDir string, onConflict vfs.Policy) (vfs.PasteResult, error) {
	return v.Paste(dstDir, true, srcs, onConflict)
}
func (v VirtualDisk) ListTrash() []vfs.TrashRecord           { return v.TrashList() }
func (v VirtualDisk) DeletePermanently(paths []string) error { return v.Delete(paths) }
func (v VirtualDisk) Usage() (vfs.DiskInfo, error)           { return v.Disk() }

func (v VirtualDisk) Open(p string) (*os.File, error) {
	return openDumped(func(host string) error { return v.Dump(p, host) })
}

func (v VirtualDisk) OpenTrash(id string) (*os.File, string, error) {
	var name string
	f, err := openDumped(func(host string) error {
		r, err := v.DumpTrash(id, host)
		name = r.OrigName
		return err
	})
	return f, name, err
}

// openDumped copies a file out of the image with dump and opens the copy. The
// copy has no name any more, so it is gone when the caller closes it.
// shortcut: every call dumps the whole file again (each video Range request too);
// cache dumps by inode + generation if large media gets slow.
func openDumped(dump func(host string) error) (*os.File, error) {
	tmp, err := os.CreateTemp("", "recovery-lab-raw-*")
	if err != nil {
		return nil, err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	if err := dump(tmp.Name()); err != nil {
		return nil, err
	}
	return os.Open(tmp.Name())
}

// ImageSource is the Source on an image file.
type ImageSource struct {
	path string
	mu   sync.Mutex
	f    *os.File
}

// NewImageSource returns the Source for the image at path. It is opened when it is first read.
func NewImageSource(path string) *ImageSource { return &ImageSource{path: path} }

// ReaderAt opens the image strictly read-only: recovery must never alter the evidence.
func (s *ImageSource) ReaderAt() (io.ReaderAt, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		f, err := os.Open(s.path)
		if err != nil {
			return nil, 0, err
		}
		s.f = f
	}
	st, err := s.f.Stat()
	if err != nil {
		return nil, 0, err
	}
	return s.f, st.Size(), nil
}

func (s *ImageSource) Describe() SourceInfo {
	return SourceInfo{ID: Virtual, Name: "Virtual disk", Image: filepath.Base(s.path)}
}

func (s *ImageSource) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return nil
	}
	err := s.f.Close()
	s.f = nil
	return err
}

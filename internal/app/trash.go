package app

import (
	"os"

	"recovery-lab/internal/vfs"
)

// Trash is the Trash folder. Files.Trash moves items into it.
type Trash struct{ fs *vfs.FS }

// List returns the trashed items.
func (s *Trash) List() []vfs.TrashRecord { return s.fs.TrashList() }

// Open opens a trashed file and returns it with its name. The caller closes it.
func (s *Trash) Open(id string) (*os.File, string, error) {
	var name string
	f, err := openDumped(func(host string) error {
		r, err := s.fs.DumpTrash(id, host)
		name = r.OrigName
		return err
	})
	return f, name, err
}

// Restore puts items back where they were and returns their paths. Parents
// also restores trashed parent folders ("Restore the folder too?").
func (s *Trash) Restore(ids []string, parents bool) ([]string, error) {
	return s.fs.Restore(ids, parents)
}

// Delete deletes items permanently.
func (s *Trash) Delete(ids []string) error { return s.fs.DeleteTrash(ids) }

// Empty deletes everything in the Trash permanently.
func (s *Trash) Empty() error { return s.fs.EmptyTrash() }

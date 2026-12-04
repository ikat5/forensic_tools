package app

import (
	"os"

	"recovery-lab/internal/storage"
	"recovery-lab/internal/vfs"
)

// Trash is the Trash folder. Files.Trash moves items into it.
type Trash struct{ st storage.Storage }

// List returns the trashed items.
func (s *Trash) List() []vfs.TrashRecord { return s.st.ListTrash() }

// Open opens a trashed file and returns it with its name. The caller closes it.
func (s *Trash) Open(id string) (*os.File, string, error) { return s.st.OpenTrash(id) }

// Restore puts items back where they were and returns their paths. Parents
// also restores trashed parent folders ("Restore the folder too?").
func (s *Trash) Restore(ids []string, parents bool) ([]string, error) {
	return s.st.Restore(ids, parents)
}

// Delete deletes items permanently.
func (s *Trash) Delete(ids []string) error { return s.st.DeleteTrash(ids) }

// Empty deletes everything in the Trash permanently.
func (s *Trash) Empty() error { return s.st.EmptyTrash() }

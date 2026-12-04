// Package storage has the two interfaces between the application and the disk:
// Storage, where the user's files live, and Source, what a scan reads. The
// virtual disk is the only implementation of both for now; a version for the
// real home folder and real disks adds others (DESKTOP_APP_PROMPT section 6).
package storage

import (
	"io"
	"os"

	"recovery-lab/internal/vfs"
)

// Virtual is the value of --storage for VirtualDisk, and the ID of its Source.
const Virtual = "virtual"

// Storage is where files live. Calls take several items where the user
// interface can select several, so that each call is one change of the disk.
// Errors are those of package vfs (ErrNotFound, ErrExists, …).
type Storage interface {
	// List returns a folder; hidden includes dot-files.
	List(dir string, hidden bool) ([]vfs.Entry, error)
	Stat(p string) (vfs.Info, error)
	// Open opens a file for reading. The caller closes it.
	Open(p string) (*os.File, error)
	Mkdir(dir, name string) (string, error)
	// Create stores r as a new file and returns its path: a taken name becomes "name (2).ext".
	Create(dir, name string, r io.Reader) (string, error)
	SaveText(p string, data []byte) error
	Rename(p, newName string) (string, error)
	// Copy and Move also take trashed items and files of the host as sources.
	Copy(srcs []vfs.Source, dstDir string, onConflict vfs.Policy) (vfs.PasteResult, error)
	Move(srcs []vfs.Source, dstDir string, onConflict vfs.Policy) (vfs.PasteResult, error)

	Star(p string, on bool) error
	Starred() ([]vfs.Entry, error)
	Recent() ([]vfs.Entry, error)
	Search(root, q string) ([]vfs.Entry, error)

	// Trash moves items to the Trash and returns their ids there.
	Trash(paths []string) ([]string, error)
	ListTrash() []vfs.TrashRecord
	// OpenTrash opens a trashed file and returns it with its name. The caller closes it.
	OpenTrash(id string) (*os.File, string, error)
	// Restore puts trashed items back and returns their paths; parents also restores their trashed folders.
	Restore(ids []string, parents bool) ([]string, error)
	// DeletePermanently deletes items that are not in the Trash, DeleteTrash those that are.
	DeletePermanently(paths []string) error
	DeleteTrash(ids []string) error
	EmptyTrash() error

	Usage() (vfs.DiskInfo, error)
}

// Source is what the recovery engine scans. It is only ever read.
type Source interface {
	// ReaderAt returns the bytes and their number. They stay readable until Close.
	ReaderAt() (io.ReaderAt, int64, error)
	Describe() SourceInfo
	Close() error
}

// SourceInfo describes a Source to the user.
type SourceInfo struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Image string `json:"image"` // the name of the file or device
}

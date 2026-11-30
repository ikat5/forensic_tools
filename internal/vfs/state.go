package vfs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"time"
)

// FileMeta is what the app remembers about one live inode. It lives in the
// state file, never in the image: writing it inside would overwrite deleted data.
type FileMeta struct {
	SHA256  string    `json:"sha256,omitempty"`
	Size    int64     `json:"size"`
	Created time.Time `json:"created"`
	Starred bool      `json:"starred"`
}

// TrashRecord is one item in the Trash. The item stays in its folder,
// renamed to PhysicalName (".trash-<id>"). PhysDir is where it sits now; it
// equals Dir except while a parent folder is in the Trash too.
type TrashRecord struct {
	ID           string    `json:"id"`
	OrigName     string    `json:"origName"`
	Dir          string    `json:"dir"`
	PhysDir      string    `json:"physDir"`
	PhysicalName string    `json:"physicalName"`
	Inode        uint32    `json:"inode"`
	IsDir        bool      `json:"isDir"`
	Size         int64     `json:"size"`
	TrashedAt    time.Time `json:"trashedAt"`
}

// OrigPath is the path the item had before it was trashed.
func (r TrashRecord) OrigPath() string { return path.Join(r.Dir, r.OrigName) }

func (r TrashRecord) physPath() string { return path.Join(r.PhysDir, r.PhysicalName) }

// DeletedEntry records one file that was permanently deleted, so that
// recovery can name it and prove a recovered copy is byte-identical.
type DeletedEntry struct {
	Inode        uint32    `json:"inode"`
	OriginalPath string    `json:"originalPath"`
	SHA256       string    `json:"sha256"`
	Size         int64     `json:"size"`
	Type         string    `json:"type"`
	DeletedAt    time.Time `json:"deletedAt"`
}

// State is the content of disk/web-state.json.
type State struct {
	Version    int                  `json:"version"`
	FSUUID     string               `json:"fsUUID"`
	Files      map[string]*FileMeta `json:"files"`
	Trash      []*TrashRecord       `json:"trash"`
	DeletedLog []DeletedEntry       `json:"deletedLog"`
	Restored   []string             `json:"restored"`
	Recent     []string             `json:"recent"`
}

const stateVersion = 1

func newState(uuid string) *State {
	return &State{Version: stateVersion, FSUUID: uuid, Files: map[string]*FileMeta{},
		Trash: []*TrashRecord{}, DeletedLog: []DeletedEntry{}, Restored: []string{}, Recent: []string{}}
}

// loadState reads the state file. A missing file, or one made for another
// filesystem UUID, gives a fresh state. A corrupt file is an error: dropping
// it silently would orphan every item in the Trash.
func loadState(file, uuid string) (*State, error) {
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return newState(uuid), nil
	}
	if err != nil {
		return nil, err
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, fmt.Errorf("state file %s is corrupt (start with --reset): %w", file, err)
	}
	if st.FSUUID != uuid || st.Version != stateVersion {
		return newState(uuid), nil
	}
	if st.Files == nil {
		st.Files = map[string]*FileMeta{}
	}
	return &st, nil
}

// saveState writes the state atomically: a temp file in the same folder
// (rename only works within one filesystem), fsync, then rename.
func saveState(file string, st *State) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), filepath.Base(file)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err = tmp.Write(b); err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}

func inoKey(ino uint32) string { return strconv.FormatUint(uint64(ino), 10) }

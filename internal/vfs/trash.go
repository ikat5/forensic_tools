package vfs

import (
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"

	"recovery-lab/internal/disk"
)

// deepestFirst cleans paths with mutablePath and orders children before
// parents, so trashing or deleting "/A/b" and "/A" together works.
func deepestFirst(paths []string) ([]string, error) {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		c, err := mutablePath(p)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return strings.Count(out[i], "/") > strings.Count(out[j], "/")
	})
	return out, nil
}

// Trash moves items to the Trash by renaming them in place to a hidden
// ".trash-<id>". It returns the new Trash ids (for Undo).
func (f *FS) Trash(paths []string) (ids []string, err error) {
	clean, err := deepestFirst(paths)
	if err != nil {
		return nil, err
	}
	defer f.begin()(&err)
	for _, p := range clean {
		in, err := disk.Stat(f.img, p)
		if err != nil {
			return ids, err
		}
		id := f.newTrashID()
		dir, name, phys := path.Dir(p), path.Base(p), trashPrefix+id
		if err := f.rename(dir, name, phys); err != nil {
			return ids, err
		}
		f.rebase(p, path.Join(dir, phys), "", "") // items trashed earlier from inside p
		size := in.Size
		if in.IsDir {
			size = 0
		}
		f.st.Trash = append(f.st.Trash, &TrashRecord{ID: id, OrigName: name, Dir: dir, PhysDir: dir,
			PhysicalName: phys, Inode: in.Inode, IsDir: in.IsDir, Size: size, TrashedAt: now()})
		ids = append(ids, id)
	}
	return ids, nil
}

// TrashList returns the Trash, most recently trashed first.
func (f *FS) TrashList() []TrashRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]TrashRecord, len(f.st.Trash))
	for i, r := range f.st.Trash {
		out[len(out)-1-i] = *r
	}
	return out
}

// Restore puts trashed items back where they came from ("name (restored).ext"
// if the name is taken) and returns their new paths. If an item's parent
// folder is in the Trash too, it fails with ErrParentTrashed unless
// withParents is set ("Restore the folder too?"), which restores the parents first.
func (f *FS) Restore(ids []string, withParents bool) (paths []string, err error) {
	defer f.begin()(&err)
	for _, id := range ids {
		p, err := f.restoreOne(id, withParents)
		if err != nil {
			return paths, err
		}
		paths = append(paths, p)
	}
	return paths, nil
}

func (f *FS) restoreOne(id string, withParents bool) (string, error) {
	r := f.trashByID(id)
	if r == nil {
		return "", fmt.Errorf("%w: trash item %s", ErrNotFound, id)
	}
	if a := f.trashedAncestor(r); a != nil {
		if !withParents {
			return "", fmt.Errorf("%w: %q is inside the trashed folder %q", ErrParentTrashed, r.OrigName, a.OrigName)
		}
		if _, err := f.restoreOne(a.ID, true); err != nil {
			return "", err
		}
	}
	// No trashed ancestor left, so PhysDir is a live folder (and equals Dir).
	taken, err := f.names(r.PhysDir)
	if err != nil {
		return "", err
	}
	name := r.OrigName
	if taken[name] {
		name = unique(taken, name, r.IsDir, "restored", 1)
	}
	np := path.Join(r.PhysDir, name)
	if err := f.rename(r.PhysDir, r.PhysicalName, name); err != nil {
		return "", err
	}
	f.removeTrash(r.ID)
	f.rebase(r.physPath(), np, r.OrigPath(), np)
	return np, nil
}

// DeleteTrash permanently deletes trashed items (logging every file).
func (f *FS) DeleteTrash(ids []string) (err error) {
	defer f.begin()(&err)
	for _, id := range ids {
		if r := f.trashByID(id); r != nil { // gone already if it was inside a folder deleted above
			if err := f.deleteTrashed(r); err != nil {
				return err
			}
		}
	}
	return nil
}

// EmptyTrash permanently deletes everything in the Trash.
func (f *FS) EmptyTrash() (err error) {
	defer f.begin()(&err)
	for len(f.st.Trash) > 0 {
		if err := f.deleteTrashed(f.st.Trash[0]); err != nil {
			return err
		}
	}
	return nil
}

func (f *FS) deleteTrashed(r *TrashRecord) error {
	err := f.deleteTree(r.physPath(), r.OrigPath())
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	f.removeTrash(r.ID) // a missing item has nothing left to delete
	return nil
}

// Delete permanently deletes live items (Shift+Delete), logging every file.
func (f *FS) Delete(paths []string) (err error) {
	clean, err := deepestFirst(paths)
	if err != nil {
		return err
	}
	defer f.begin()(&err)
	for _, p := range clean {
		if err := f.deleteTree(p, p); err != nil {
			return err
		}
	}
	return nil
}

// deleteTree permanently deletes the item at the image path phys, whose
// user-visible path is logical (they differ inside the Trash).
func (f *FS) deleteTree(phys, logical string) error {
	in, err := disk.Stat(f.img, phys)
	if err != nil {
		return err
	}
	return f.deleteNode(phys, logical, disk.Entry{Inode: in.Inode, IsDir: in.IsDir, Size: in.Size})
}

// deleteNode deletes a file, or a folder depth-first. A trashed item found
// inside is deleted too, and its Trash record dropped.
func (f *FS) deleteNode(phys, logical string, e disk.Entry) error {
	if !e.IsDir {
		return f.deleteFile(phys, logical, e.Inode, e.Size)
	}
	children, err := disk.List(f.img, phys)
	if err != nil {
		return err
	}
	for _, c := range children {
		cp, cl := path.Join(phys, c.Name), path.Join(logical, c.Name)
		var nested *TrashRecord
		if r := f.trashByID(strings.TrimPrefix(c.Name, trashPrefix)); r != nil && r.physPath() == cp {
			nested, cl = r, r.OrigPath()
		}
		if err := f.deleteNode(cp, cl, c); err != nil {
			return err
		}
		if nested != nil {
			f.removeTrash(nested.ID)
		}
	}
	if err := f.rmdir(phys); err != nil {
		return err
	}
	delete(f.st.Files, inoKey(e.Inode))
	return nil
}

// deleteFile logs the file in the deleted log, then removes it.
func (f *FS) deleteFile(phys, logical string, ino uint32, size int64) error {
	var sum string
	if m := f.st.Files[inoKey(ino)]; m != nil {
		sum = m.SHA256
	}
	if sum == "" {
		var err error
		if sum, err = f.hashImage(phys); err != nil {
			return err
		}
	}
	f.st.DeletedLog = append(f.st.DeletedLog, DeletedEntry{Inode: ino, OriginalPath: logical,
		SHA256: sum, Size: size, Type: TypeOf(path.Base(logical), false), DeletedAt: now()})
	if err := f.remove(phys); err != nil {
		f.st.DeletedLog = f.st.DeletedLog[:len(f.st.DeletedLog)-1]
		return err
	}
	delete(f.st.Files, inoKey(ino))
	f.unmarkRestored(sum)
	return nil
}

// DeletedLog returns a copy of the permanently-deleted-file log, oldest first.
func (f *FS) DeletedLog() []DeletedEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]DeletedEntry(nil), f.st.DeletedLog...)
}

// rebase follows a folder that moved from oldPhys to newPhys: Trash records
// sitting inside it get the new PhysDir, and, when oldDir is set, a Dir
// under oldDir moves to newDir (the user-visible location follows a rename).
func (f *FS) rebase(oldPhys, newPhys, oldDir, newDir string) {
	for _, r := range f.st.Trash {
		if !under(r.PhysDir, oldPhys) {
			continue
		}
		r.PhysDir = newPhys + r.PhysDir[len(oldPhys):]
		if oldDir != "" && under(r.Dir, oldDir) {
			r.Dir = newDir + r.Dir[len(oldDir):]
		}
	}
}

// trashedAncestor returns a trashed folder that r sits inside, or nil.
func (f *FS) trashedAncestor(r *TrashRecord) *TrashRecord {
	for _, a := range f.st.Trash {
		if a != r && a.IsDir && under(r.PhysDir, a.physPath()) {
			return a
		}
	}
	return nil
}

func (f *FS) trashByID(id string) *TrashRecord {
	for _, r := range f.st.Trash {
		if r.ID == id {
			return r
		}
	}
	return nil
}

func (f *FS) removeTrash(id string) {
	for i, r := range f.st.Trash {
		if r.ID == id {
			f.st.Trash = append(f.st.Trash[:i], f.st.Trash[i+1:]...)
			return
		}
	}
}

func (f *FS) newTrashID() string {
	for {
		if id := "t_" + randHex(4); f.trashByID(id) == nil {
			return id
		}
	}
}

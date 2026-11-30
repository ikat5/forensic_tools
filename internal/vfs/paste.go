package vfs

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"recovery-lab/internal/disk"
)

// Policy says what Paste does when the destination already has the name.
type Policy string

// Conflict policies, as in Ubuntu's "File conflict" dialog.
const (
	Ask      Policy = "ask"     // report the conflict, change nothing
	Skip     Policy = "skip"    // leave the existing item
	KeepBoth Policy = "keep"    // paste as "name (2).ext"
	Replace  Policy = "replace" // permanently delete the existing item first
)

// Source kinds.
const (
	KindFS    = "fs"    // a live item in the image
	KindTrash = "trash" // a trashed item: pasting restores it to the destination
	KindHost  = "host"  // a host file outside the image, e.g. a recovered file
)

// Source is one item to paste.
type Source struct {
	Kind     string `json:"kind"`
	Path     string `json:"path,omitempty"` // KindFS
	ID       string `json:"id,omitempty"`   // KindTrash
	HostPath string `json:"-"`              // KindHost: absolute host path
	Name     string `json:"name,omitempty"` // KindHost: name to use (sanitized)
}

// Done is one pasted item and where it ended up.
type Done struct {
	Source Source `json:"source"`
	Path   string `json:"path"`
}

// Conflict is an item that was not pasted because its name is taken.
type Conflict struct {
	Source Source `json:"source"`
	Name   string `json:"name"`
	IsDir  bool   `json:"isDir"`
}

// PasteResult reports what Paste did.
type PasteResult struct {
	Done      []Done     `json:"done"`
	Conflicts []Conflict `json:"conflicts"`
	Skipped   []Source   `json:"skipped"`
}

// Paste copies (cut=false) or moves (cut=true) sources into the folder dest,
// the way Ubuntu Files does:
//   - copying into the item's own folder makes "name (copy).ext", "name (copy 2).ext", …;
//     cutting into its own folder does nothing;
//   - a name taken in dest is handled by pol (Ask returns it in Conflicts
//     and changes nothing for that item; the other items are pasted);
//   - a folder cannot be pasted into itself or its subfolders (ErrIntoItself);
//   - a file moves by relinking (same inode); a folder moves by copy + permanent delete.
//
// Pasting a trashed item restores it into dest. It stops at the first error;
// the result lists what was done before it.
func (f *FS) Paste(dest string, cut bool, srcs []Source, pol Policy) (res PasteResult, err error) {
	res = PasteResult{Done: []Done{}, Conflicts: []Conflict{}, Skipped: []Source{}}
	switch pol {
	case "":
		pol = Ask
	case Ask, Skip, KeepBoth, Replace:
	default:
		return res, fmt.Errorf("%w: unknown conflict policy %q", ErrInvalidArg, pol)
	}
	if dest, err = CleanPath(dest); err != nil {
		return res, err
	}
	defer f.begin()(&err)
	if err = f.requireDir(dest); err != nil {
		return res, err
	}
	for _, s := range srcs {
		if err = f.pasteOne(dest, cut, s, pol, &res); err != nil {
			return res, err
		}
	}
	return res, nil
}

func (f *FS) pasteOne(dest string, cut bool, s Source, pol Policy, res *PasteResult) error {
	var (
		srcDir, srcName, want, logical string
		isDir                          bool
		rec                            *TrashRecord
	)
	switch s.Kind {
	case KindFS:
		p, err := mutablePath(s.Path)
		if err != nil {
			return err
		}
		in, err := disk.Stat(f.img, p)
		if err != nil {
			return err
		}
		srcDir, srcName, want, logical, isDir = path.Dir(p), path.Base(p), path.Base(p), p, in.IsDir
	case KindTrash:
		if rec = f.trashByID(s.ID); rec == nil {
			return fmt.Errorf("%w: trash item %s", ErrNotFound, s.ID)
		}
		srcDir, srcName, want, logical, isDir = rec.PhysDir, rec.PhysicalName, rec.OrigName, rec.OrigPath(), rec.IsDir
		cut = true
	case KindHost:
		if !filepath.IsAbs(s.HostPath) {
			return fmt.Errorf("%w: host path %q is not absolute", ErrInvalidArg, s.HostPath)
		}
		st, err := os.Stat(s.HostPath)
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() {
			return fmt.Errorf("%w: %s is not a regular file", ErrInvalidArg, s.HostPath)
		}
		want = s.Name
		if want == "" {
			want = filepath.Base(s.HostPath)
		}
		want = Sanitize(want)
	default:
		return fmt.Errorf("%w: unknown source kind %q", ErrInvalidArg, s.Kind)
	}
	src := path.Join(srcDir, srcName)
	if s.Kind != KindHost && isDir && under(dest, src) {
		return fmt.Errorf("%w: %s", ErrIntoItself, logical)
	}

	taken, err := f.names(dest)
	if err != nil {
		return err
	}
	name := want
	switch {
	case s.Kind == KindFS && srcDir == dest:
		if cut {
			res.Done = append(res.Done, Done{s, src})
			return nil
		}
		name = unique(taken, want, isDir, "copy", 1)
	case taken[want]:
		switch pol {
		case Skip:
			res.Skipped = append(res.Skipped, s)
			return nil
		case KeepBoth:
			name = unique(taken, want, isDir, "", 2)
		case Replace:
			target := path.Join(dest, want)
			if s.Kind != KindHost && under(src, target) {
				return fmt.Errorf("%w: %s contains the item being pasted", ErrIntoItself, target)
			}
			if err := f.deleteTree(target, target); err != nil {
				return err
			}
		default:
			res.Conflicts = append(res.Conflicts, Conflict{s, want, isDir})
			return nil
		}
	}

	np := path.Join(dest, name)
	switch {
	case s.Kind == KindHost:
		var ino uint32
		if ino, err = f.importFile(s.HostPath, dest, name); err == nil {
			f.markRestored(f.st.Files[inoKey(ino)].SHA256)
		}
	case cut:
		err = f.move(srcDir, srcName, dest, name, isDir, logical)
	default:
		err = f.copyTree(src, dest, name, isDir, false)
	}
	if err != nil {
		return err
	}
	if rec != nil {
		f.removeTrash(rec.ID)
	}
	if !isDir {
		f.addRecent(np)
	}
	res.Done = append(res.Done, Done{s, np})
	return nil
}

// move moves srcDir/srcName to dstDir/dstName. logical is the source's
// user-visible path (it differs from the image path for trashed items).
func (f *FS) move(srcDir, srcName, dstDir, dstName string, isDir bool, logical string) error {
	src, dst := path.Join(srcDir, srcName), path.Join(dstDir, dstName)
	switch {
	case srcDir == dstDir:
		if err := f.rename(srcDir, srcName, dstName); err != nil {
			return err
		}
	case !isDir:
		// MoveFile keeps the name, so a new name is set via a hidden temp name.
		name := srcName
		if srcName != dstName {
			name = tmpPrefix + randHex(6)
			if err := f.rename(srcDir, srcName, name); err != nil {
				return err
			}
		}
		if err := f.moveFile(srcDir, name, dstDir); err != nil {
			return err
		}
		if name != dstName {
			return f.rename(dstDir, name, dstName)
		}
	default:
		// debugfs cannot move a folder (its ".." would be wrong): copy it,
		// trashed children included, then delete the original.
		if err := f.copyTree(src, dstDir, dstName, true, true); err != nil {
			return err
		}
		f.rebase(src, dst, logical, dst) // before deleting, so carried Trash records survive
		return f.deleteTree(src, logical)
	}
	f.rebase(src, dst, logical, dst)
	return nil
}

// copyTree copies the image item src to dstDir/dstName. Trashed children
// are copied only when carryTrash is set (moves), never for a plain copy.
func (f *FS) copyTree(src, dstDir, dstName string, isDir, carryTrash bool) error {
	if !isDir {
		tmp, err := tempFile()
		if err != nil {
			return err
		}
		defer os.Remove(tmp)
		if err := disk.Dump(f.img, src, tmp); err != nil {
			return err
		}
		_, err = f.importFile(tmp, dstDir, dstName)
		return err
	}
	if err := f.mkdir(dstDir, dstName); err != nil {
		return err
	}
	children, err := disk.List(f.img, src)
	if err != nil {
		return err
	}
	dst := path.Join(dstDir, dstName)
	for _, c := range children {
		if strings.HasPrefix(c.Name, tmpPrefix) || (strings.HasPrefix(c.Name, trashPrefix) && !carryTrash) {
			continue
		}
		if err := f.copyTree(path.Join(src, c.Name), dst, c.Name, c.IsDir, carryTrash); err != nil {
			return err
		}
	}
	return nil
}

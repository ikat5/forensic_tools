package app

import (
	"os"
	"path"

	"recovery-lab/internal/vfs"
)

// Files is the file manager: folders, files, clipboard, Recent, Starred, Search.
type Files struct {
	*vfs.FS
	rec *Recover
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

// Open opens the file p and returns it with its name. The caller closes it.
func (s *Files) Open(p string) (*os.File, string, error) {
	f, err := openDumped(func(host string) error { return s.Dump(p, host) })
	return f, path.Base(p), err
}

// KindRecovered is a Source on the Recover page. The other kinds are vfs.KindFS and vfs.KindTrash.
const KindRecovered = "recovered"

// Source is an item to paste, as the user interface names it.
type Source struct {
	Kind   string `json:"kind"` // fs | trash | recovered
	Path   string `json:"path,omitempty"`
	ScanID string `json:"scanId,omitempty"`
	ID     string `json:"id,omitempty"`
}

// Done is a pasted item and where it ended up.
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

// PasteResult is what Paste did.
type PasteResult struct {
	Done      []Done     `json:"done"`
	Conflicts []Conflict `json:"conflicts"`
	Skipped   []Source   `json:"skipped"`
}

// Paste is the one operation behind Ctrl+V, Paste Into Folder, Move to…,
// Copy to… and every drop. Recovered sources are copied out of their scan
// first and pasted as host files. On an error the result says what was done before it.
func (s *Files) Paste(dest string, cut bool, sources []Source, pol vfs.Policy) (PasteResult, error) {
	out := PasteResult{Done: []Done{}, Conflicts: []Conflict{}, Skipped: []Source{}}
	srcs := make([]vfs.Source, len(sources))
	byHost := map[string]Source{}
	recovered := map[string][]int{} // scanId → indexes into srcs
	for i, a := range sources {
		switch a.Kind {
		case vfs.KindFS:
			srcs[i] = vfs.Source{Kind: vfs.KindFS, Path: a.Path}
		case vfs.KindTrash:
			srcs[i] = vfs.Source{Kind: vfs.KindTrash, ID: a.ID}
		case KindRecovered:
			recovered[a.ScanID] = append(recovered[a.ScanID], i)
		default:
			return out, BadRequest("unknown source kind %q", a.Kind)
		}
	}
	for scanID, idx := range recovered {
		ids := make([]string, len(idx))
		for j, i := range idx {
			ids[j] = sources[i].ID
		}
		hs, cleanup, err := s.rec.Sources(scanID, ids)
		defer cleanup()
		if err != nil {
			return out, err
		}
		for j, i := range idx {
			srcs[i] = hs[j]
			byHost[hs[j].HostPath] = sources[i]
		}
	}
	back := func(v vfs.Source) Source {
		switch v.Kind {
		case vfs.KindHost:
			return byHost[v.HostPath]
		case vfs.KindTrash:
			return Source{Kind: v.Kind, ID: v.ID}
		}
		return Source{Kind: v.Kind, Path: v.Path}
	}

	res, err := s.FS.Paste(dest, cut, srcs, pol)
	for _, d := range res.Done {
		out.Done = append(out.Done, Done{back(d.Source), d.Path})
	}
	for _, c := range res.Conflicts {
		out.Conflicts = append(out.Conflicts, Conflict{back(c.Source), c.Name, c.IsDir})
	}
	for _, k := range res.Skipped {
		out.Skipped = append(out.Skipped, back(k))
	}
	return out, err
}

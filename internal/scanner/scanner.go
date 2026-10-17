// Package scanner ties the whole recovery together. It runs three passes in
// order of reliability:
//
//	Pass A  deleted-inode  inodes whose extent tree survived the delete
//	Pass B  journal-ghost  extent trees resurrected from jbd2 history
//	Pass C  signature-carve raw magic scan, needs no metadata at all
//
// It also recovers original filenames from directory slack space, and skips
// duplicate content by SHA-256.
package scanner

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"recovery-lab/internal/carver"
	"recovery-lab/internal/ext4"
	"recovery-lab/internal/filetypes"
	"recovery-lab/internal/journal"
	"recovery-lab/internal/report"
)

// Options controls a recovery run.
type Options struct {
	Filter    []filetypes.Category
	OutDir    string
	DoInode   bool
	DoJournal bool
	DoCarve   bool
	MaxCarve  int
	Verbose   bool
}

// Scanner holds run state.
type Scanner struct {
	dev     *ext4.Device
	gds     []ext4.GroupDesc
	opt     Options
	names   map[uint32]string
	seen    map[string]bool
	claimed map[uint64]bool // blocks already recovered by inode/journal passes
}

// New builds a scanner and reads the group descriptors up front.
func New(dev *ext4.Device, opt Options) (*Scanner, error) {
	gds, err := dev.GroupDescs()
	if err != nil {
		return nil, err
	}
	return &Scanner{
		dev: dev, gds: gds, opt: opt,
		names: map[uint32]string{}, seen: map[string]bool{},
		claimed: map[uint64]bool{},
	}, nil
}

func (s *Scanner) logf(f string, a ...any) {
	if s.opt.Verbose {
		fmt.Printf(f+"\n", a...)
	}
}

// Run executes every enabled pass and returns the recovered files.
func (s *Scanner) Run() ([]report.Result, error) {
	if err := os.MkdirAll(s.opt.OutDir, 0o755); err != nil {
		return nil, err
	}
	s.recoverNames()
	s.logf("[*] recovered %d filename(s) from directory entries", len(s.names))

	var all []report.Result
	if s.opt.DoInode {
		a := s.passInodes()
		s.logf("[*] pass A (deleted inodes): %d file(s)", len(a))
		all = append(all, a...)
	}
	if s.opt.DoJournal {
		b, err := s.passJournal()
		if err != nil {
			s.logf("[!] journal pass skipped: %v", err)
		} else {
			s.logf("[*] pass B (journal ghosts): %d file(s)", len(b))
			all = append(all, b...)
		}
	}
	if s.opt.DoCarve {
		c := s.passCarve()
		s.logf("[*] pass C (carving): %d file(s)", len(c))
		all = append(all, c...)
	}
	report.Sort(all)
	return all, nil
}

// -------------------------------------------------------------- pass A

func (s *Scanner) passInodes() []report.Result {
	var out []report.Result
	sb := s.dev.SB
	for _, gd := range s.gds {
		if gd.InodeTable == 0 {
			continue
		}
		for i := uint32(0); i < sb.InodesPerGroup; i++ {
			num := gd.Group*sb.InodesPerGroup + i + 1
			in, err := s.dev.ReadInode(num, s.gds)
			if err != nil {
				continue
			}
			if !in.IsDeleted() || !in.PlausibleFile() || !in.HasExtentTree() {
				continue
			}
			if r, ok := s.extract(in, report.MethodInode, 0); ok {
				out = append(out, r)
			}
		}
	}
	return out
}

// -------------------------------------------------------------- pass B

func (s *Scanner) passJournal() ([]report.Result, error) {
	j, err := journal.Open(s.dev, s.gds)
	if err != nil {
		return nil, err
	}
	s.logf("[*] journal: %d blocks, incompat=0x%x", j.NumBlocks(), j.Incompat)
	ghosts, err := j.RecoverInodes(s.dev, s.gds)
	if err != nil {
		return nil, err
	}
	s.logf("[*] journal held %d historical inode copies with intact pointers", len(ghosts))

	// Newest transaction first, so a later good copy wins over an older one.
	sort.Slice(ghosts, func(a, b int) bool { return ghosts[a].Sequence > ghosts[b].Sequence })

	var out []report.Result
	for _, g := range ghosts {
		// Skip inodes that are currently alive; those files are not lost.
		if live, err := s.dev.ReadInode(g.Inode.Num, s.gds); err == nil && live.InUse() {
			continue
		}
		if r, ok := s.extract(g.Inode, report.MethodJournal, g.Sequence); ok {
			out = append(out, r)
		}
	}
	return out, nil
}

// -------------------------------------------------------------- pass C

func (s *Scanner) passCarve() []report.Result {
	var out []report.Result
	carver.Scan(s.dev, s.opt.Filter,
		func(block uint64) bool { return s.claimed[block] }, // skip claimed blocks
		func(h carver.Hit) bool {
			r, ok := s.write(h.Data, report.Result{
				Method:   report.MethodCarve,
				Category: h.Match.Category,
				Ext:      h.Match.Ext,
				Format:   h.Match.Name,
				Size:     uint64(len(h.Data)),
				FirstBlk: h.Block,
			})
			if ok {
				out = append(out, r)
			}
			return s.opt.MaxCarve == 0 || len(out) < s.opt.MaxCarve
		})
	return out
}

// ---------------------------------------------------------- extract/write

func (s *Scanner) extract(in *ext4.Inode, method report.Method, seq uint32) (report.Result, bool) {
	exts, err := s.dev.Extents(in)
	if err != nil || len(exts) == 0 {
		return report.Result{}, false
	}
	data, err := s.dev.ReadFileData(exts, in.Size())
	if err != nil || len(data) == 0 {
		return report.Result{}, false
	}
	m := filetypes.Identify(data)
	// A recovered filename knows the true extension. Some formats share one
	// magic number (ZIP and DOCX are both PK\x03\x04), so apply the real
	// extension BEFORE filtering, letting it correct the category first.
	name := s.names[in.Num]
	if name != "" {
		if ext := filetypes.ExtFromName(name); ext != "" {
			m.Ext = ext
			if cat, ok := filetypes.CategoryForExt(ext); ok {
				m.Category = cat
			}
		}
	}
	if !filetypes.Wanted(s.opt.Filter, m.Category) {
		return report.Result{}, false
	}
	res, ok := s.write(data, report.Result{
		Method:   method,
		Inode:    in.Num,
		Name:     name,
		Category: m.Category,
		Ext:      m.Ext,
		Format:   m.Name,
		Size:     in.Size(),
		FirstBlk: exts[0].Physical,
		Sequence: seq,
	})
	if ok {
		// Mark every physical block this file used, so the carve pass will not
		// report the same data again as a separate "carved" file.
		for _, ex := range exts {
			for k := uint16(0); k < ex.Length; k++ {
				s.claimed[ex.Physical+uint64(k)] = true
			}
		}
	}
	return res, ok
}

func (s *Scanner) write(data []byte, r report.Result) (report.Result, bool) {
	sum := sha256.Sum256(data)
	hexsum := hex.EncodeToString(sum[:])
	if s.seen[hexsum] {
		return report.Result{}, false // identical content already saved
	}
	s.seen[hexsum] = true
	r.SHA256 = hexsum

	dir := filepath.Join(s.opt.OutDir, string(r.Category))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return report.Result{}, false
	}
	base := r.Name
	if base == "" {
		if r.Inode != 0 {
			base = fmt.Sprintf("inode_%d.%s", r.Inode, r.Ext)
		} else {
			base = fmt.Sprintf("carved_blk%d.%s", r.FirstBlk, r.Ext)
		}
	}
	base = sanitize(base)
	path := filepath.Join(dir, base)
	for n := 1; exists(path); n++ { // never overwrite an earlier find
		ext := filepath.Ext(base)
		stem := strings.TrimSuffix(base, ext)
		path = filepath.Join(dir, fmt.Sprintf("%s_%d%s", stem, n, ext))
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return report.Result{}, false
	}
	r.OutPath = path
	return r, true
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func sanitize(s string) string {
	s = strings.ReplaceAll(s, "/", "_")
	s = strings.ReplaceAll(s, "\x00", "")
	s = strings.TrimSpace(s)
	if s == "" || s == "." || s == ".." {
		return "unnamed"
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// ---------------------------------------------------- filename recovery

// recoverNames walks every directory and records names, including entries
// hiding in the slack left when a file was unlinked (the previous entry's
// rec_len was simply enlarged to skip over the deleted one).
func (s *Scanner) recoverNames() {
	sb := s.dev.SB
	for _, gd := range s.gds {
		if gd.InodeTable == 0 {
			continue
		}
		for i := uint32(0); i < sb.InodesPerGroup; i++ {
			num := gd.Group*sb.InodesPerGroup + i + 1
			in, err := s.dev.ReadInode(num, s.gds)
			if err != nil || !in.IsDir() || !in.UsesExtents() {
				continue
			}
			exts, err := s.dev.Extents(in)
			if err != nil {
				continue
			}
			for _, ex := range exts {
				for k := uint16(0); k < ex.Length; k++ {
					blk, err := s.dev.ReadBlock(ex.Physical + uint64(k))
					if err == nil {
						s.parseDirBlock(blk)
					}
				}
			}
		}
	}
}

func (s *Scanner) parseDirBlock(blk []byte) {
	le := func(b []byte) uint32 { return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24 }
	le16 := func(b []byte) int { return int(b[0]) | int(b[1])<<8 }
	off := 0
	for off+8 <= len(blk) {
		ino := le(blk[off:])
		recLen := le16(blk[off+4:])
		nameLen := int(blk[off+6])
		if recLen < 8 || off+recLen > len(blk) {
			break
		}
		if ino != 0 && nameLen > 0 && off+8+nameLen <= len(blk) {
			s.noteName(ino, blk[off+8:off+8+nameLen])
		}
		used := (8 + nameLen + 3) &^ 3
		for p := off + used; p+8 <= off+recLen && p+8 <= len(blk); p += 4 {
			gIno := le(blk[p:])
			gLen := int(blk[p+6])
			if gIno == 0 || gLen == 0 || p+8+gLen > len(blk) {
				continue
			}
			s.noteName(gIno, blk[p+8:p+8+gLen])
		}
		off += recLen
	}
}

func (s *Scanner) noteName(ino uint32, raw []byte) {
	if ino == 0 || ino > s.dev.SB.InodesCount {
		return
	}
	name := string(raw)
	if name == "." || name == ".." || name == "" {
		return
	}
	for _, c := range raw {
		if c < 0x20 || c == '/' {
			return // reject binary garbage that only looks like a name
		}
	}
	if _, ok := s.names[ino]; !ok {
		s.names[ino] = name
	}
}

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
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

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

	// Progress, if set, gets an Event for every step of the run, on the
	// goroutine that calls Run. It never changes the results.
	Progress func(Event)
	// Ctx, if set, stops the run early; Run then returns its error.
	Ctx context.Context
}

// Scanner holds run state.
type Scanner struct {
	dev     *ext4.Device
	gds     []ext4.GroupDesc
	opt     Options
	names   map[uint32]string
	seen    map[string]bool
	claimed map[uint64]bool // blocks already recovered by inode/journal passes
	rep     reporter
	checks  []VerifyInfo // one per result, for the verify stage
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
		rep:     reporter{fn: opt.Progress},
	}, nil
}

// err is non-nil once the run was cancelled.
func (s *Scanner) err() error {
	if s.opt.Ctx == nil {
		return nil
	}
	return s.opt.Ctx.Err()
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
	sb := s.dev.SB
	s.rep.start = time.Now()
	s.rep.begin(StageOpen, fmt.Sprintf("Reading the superblock and group descriptors: %d blocks of %d bytes, %d block group(s)",
		sb.BlocksCount, sb.BlockSize, sb.GroupCount))
	s.recoverNames()
	if err := s.err(); err != nil {
		return nil, err
	}
	s.logf("[*] recovered %d filename(s) from directory entries", len(s.names))
	s.rep.flush(fmt.Sprintf("Recovered %d filename(s) from directory entries and their slack", len(s.names)))

	var all []report.Result
	if s.opt.DoInode {
		a := s.passInodes()
		if err := s.err(); err != nil {
			return nil, err
		}
		s.logf("[*] pass A (deleted inodes): %d file(s)", len(a))
		s.rep.flush(fmt.Sprintf("Pass A (deleted inodes): %d file(s)", len(a)))
		all = append(all, a...)
	}
	if s.opt.DoJournal {
		s.rep.begin(StageJournal, fmt.Sprintf("Reading the jbd2 journal (inode %d) for older inode-table copies", sb.JournalInum))
		b, err := s.passJournal()
		if cerr := s.err(); cerr != nil {
			return nil, cerr
		}
		if err != nil {
			s.logf("[!] journal pass skipped: %v", err)
			s.rep.flush(fmt.Sprintf("Journal pass skipped: %v", err))
		} else {
			s.logf("[*] pass B (journal ghosts): %d file(s)", len(b))
			s.rep.flush(fmt.Sprintf("Pass B (journal ghosts): %d file(s)", len(b)))
			all = append(all, b...)
		}
	}
	if s.opt.DoCarve {
		s.rep.begin(StageCarve, "Carving by file signature: every block no recovered file claimed")
		c := s.passCarve()
		if err := s.err(); err != nil {
			return nil, err
		}
		s.logf("[*] pass C (carving): %d file(s)", len(c))
		s.rep.flush(fmt.Sprintf("Pass C (carving): %d file(s), without names or dates", len(c)))
		all = append(all, c...)
	}
	s.verify()
	report.Sort(all)
	return all, nil
}

// verify reports the fingerprint of every result, then the end of the run.
func (s *Scanner) verify() {
	if s.opt.Progress == nil {
		return
	}
	s.rep.begin(StageVerify, fmt.Sprintf("Checking the SHA-256 and the first bytes of %d file(s)", len(s.checks)))
	for i := range s.checks {
		s.opt.Progress(Event{Stage: StageVerify, Kind: KindVerify, Done: uint64(i + 1), Total: uint64(len(s.checks)),
			Group: -1, Verify: &s.checks[i]})
	}
	ms := time.Since(s.rep.start).Milliseconds()
	s.opt.Progress(Event{Stage: StageDone, Kind: KindDone, Group: -1, ElapsedMs: ms,
		Message: fmt.Sprintf("Finished: %d file(s) in %d ms", len(s.checks), ms)})
}

// -------------------------------------------------------------- pass A

// passInodes reads every inode table and collects the deleted files that
// still have an extent tree, then follows those trees to their blocks.
func (s *Scanner) passInodes() []report.Result {
	sb := s.dev.SB
	s.rep.begin(StageInodes, fmt.Sprintf("Scanning the inode tables for deleted inodes: %d inodes of %d bytes (dtime set, 0 links)",
		sb.InodesCount, sb.InodeSize))
	perBlock := sb.BlockSize / uint32(sb.InodeSize)
	var deleted []*ext4.Inode
	for _, gd := range s.gds {
		if gd.InodeTable == 0 {
			continue
		}
		for i := uint32(0); i < sb.InodesPerGroup; i++ {
			if i%perBlock == 0 {
				if s.err() != nil {
					return nil
				}
				s.rep.tick(uint64(gd.Group*sb.InodesPerGroup+min(i+perBlock, sb.InodesPerGroup)), uint64(sb.InodesCount),
					int(gd.Group), [2]uint64{gd.InodeTable + uint64(i/perBlock), 1})
			}
			num := gd.Group*sb.InodesPerGroup + i + 1
			in, err := s.dev.ReadInode(num, s.gds)
			if err != nil {
				continue
			}
			if !in.IsDeleted() || !in.PlausibleFile() || !in.HasExtentTree() {
				continue
			}
			deleted = append(deleted, in)
		}
	}
	s.rep.flush(fmt.Sprintf("%d deleted inode(s) still have an extent tree", len(deleted)))

	s.rep.begin(StageExtents, "Following the extent trees of deleted inodes")
	var out []report.Result
	for i, in := range deleted {
		if s.err() != nil {
			return nil
		}
		at := s.gds[(in.Num-1)/sb.InodesPerGroup].InodeTable + uint64((in.Num-1)%sb.InodesPerGroup/perBlock)
		if r, ok := s.extract(in, report.MethodInode, 0, at, uint64(i+1), uint64(len(deleted))); ok {
			out = append(out, r)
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
	total := uint64(j.NumBlocks())
	j.OnRead = func(i int, fsBlock uint64) bool {
		s.rep.tick(uint64(i+1), total, int((fsBlock-uint64(s.dev.SB.FirstDataBlock))/uint64(s.dev.SB.BlocksPerGroup)),
			[2]uint64{fsBlock, 1})
		return s.err() == nil
	}
	ghosts, err := j.RecoverInodes(s.dev, s.gds)
	if err != nil {
		return nil, err
	}
	s.logf("[*] journal held %d historical inode copies with intact pointers", len(ghosts))
	s.rep.flush(fmt.Sprintf("The journal (%d blocks) held %d older inode copies with intact pointers", total, len(ghosts)))

	// Newest transaction first, so a later good copy wins over an older one.
	sort.Slice(ghosts, func(a, b int) bool { return ghosts[a].Sequence > ghosts[b].Sequence })

	var out []report.Result
	for _, g := range ghosts {
		if s.err() != nil {
			return nil, s.err()
		}
		// Skip inodes that are currently alive; those files are not lost.
		if live, err := s.dev.ReadInode(g.Inode.Num, s.gds); err == nil && live.InUse() {
			continue
		}
		if r, ok := s.extract(g.Inode, report.MethodJournal, g.Sequence, g.Block, total, total); ok {
			out = append(out, r)
		}
	}
	return out, nil
}

// -------------------------------------------------------------- pass C

func (s *Scanner) passCarve() []report.Result {
	var out []report.Result
	sb := s.dev.SB
	group := func(block uint64) int {
		return int((block - min(block, uint64(sb.FirstDataBlock))) / uint64(sb.BlocksPerGroup))
	}
	carver.Scan(s.dev, s.opt.Filter,
		func(block uint64) bool { // skip claimed blocks, and everything once cancelled
			if s.claimed[block] || s.err() != nil {
				return true
			}
			s.rep.tick(block+1, sb.BlocksCount, group(block), [2]uint64{block, 1})
			return false
		},
		func(h carver.Hit) bool {
			bs := uint64(sb.BlockSize)
			r, ok := s.write(h.Data, report.Result{
				Method:   report.MethodCarve,
				Category: h.Match.Category,
				Ext:      h.Match.Ext,
				Format:   h.Match.Name,
				Size:     uint64(len(h.Data)),
				FirstBlk: h.Block,
				Extents:  [][2]uint64{{h.Block, (uint64(len(h.Data)) + bs - 1) / bs}}, // carving assumes one run
			})
			if ok {
				out = append(out, r)
				s.rep.found(FoundFile{Group: group(h.Block), FoundIn: "carving", Extents: r.Extents,
					Type: string(r.Category), Size: r.Size, Result: r})
			}
			return s.opt.MaxCarve == 0 || len(out) < s.opt.MaxCarve
		})
	return out
}

// ---------------------------------------------------------- extract/write

// extract rebuilds the file of a deleted inode. at is the block that held the
// inode record; done and total are the progress of the pass.
func (s *Scanner) extract(in *ext4.Inode, method report.Method, seq uint32, at, done, total uint64) (report.Result, bool) {
	exts, err := s.dev.Extents(in)
	if err != nil || len(exts) == 0 {
		return report.Result{}, false
	}
	blocks := make([][2]uint64, len(exts))
	for i, ex := range exts {
		blocks[i] = [2]uint64{ex.Physical, uint64(ex.Length)}
	}
	group := int((in.Num - 1) / s.dev.SB.InodesPerGroup)
	s.rep.tick(done, total, group, blocks...)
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
		Extents:  blocks,
	})
	if ok {
		foundIn := "inode-table"
		if method == report.MethodJournal {
			foundIn = "journal"
		}
		s.rep.found(FoundFile{Inode: in.Num, Group: group, FoundIn: foundIn, CardBlock: at, Extents: blocks,
			Name: name, Type: string(res.Category), Size: res.Size, Result: res})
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
	if s.opt.Progress != nil {
		s.checks = append(s.checks, newVerifyInfo(r, data))
	}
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
			if s.err() != nil {
				return
			}
			exts, err := s.dev.Extents(in)
			if err != nil {
				continue
			}
			for _, ex := range exts {
				s.rep.tick(uint64(num), uint64(sb.InodesCount), int(gd.Group), [2]uint64{ex.Physical, uint64(ex.Length)})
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

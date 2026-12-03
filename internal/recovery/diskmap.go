package recovery

import (
	"context"
	"errors"
	"path/filepath"

	"recovery-lab/internal/ext4"
)

// What a block (or a cell of the disk map) holds.
const (
	classMeta    = 'M' // superblock, group descriptors, bitmaps
	classInodes  = 'I' // inode table
	classJournal = 'J'
	classUsed    = 'U'
	classFree    = 'F'
)

// Cell counts of the disk map.
const (
	DefaultCells = 576
	minCells     = 16
	maxCells     = 4096
)

// layout is what every block of the disk holds at one generation.
type layout struct {
	gen        uint64
	image      string
	blockSize  uint32
	firstBlock uint64
	perGroup   uint64
	class      []byte // one letter per block
}

// DiskMap is the disk drawn as cells of BlocksPerCell blocks each.
type DiskMap struct {
	Generation     uint64      `json:"generation"`
	Image          string      `json:"image"`
	TotalBlocks    uint64      `json:"totalBlocks"`
	BlockSize      uint32      `json:"blockSize"`
	BlocksPerCell  uint64      `json:"blocksPerCell"`
	BlocksPerGroup uint64      `json:"blocksPerGroup"`
	Groups         []GroupSpan `json:"groups"`
	Cells          string      `json:"cells"`
}

// GroupSpan is the cells one block group covers.
type GroupSpan struct {
	FirstCell uint64 `json:"firstCell"`
	LastCell  uint64 `json:"lastCell"`
}

// readLayout classifies every block from the superblock, the group
// descriptors, the block bitmaps and the journal inode. It only reads.
func readLayout(dev *ext4.Device, img string, gen uint64) (*layout, error) {
	sb := dev.SB
	gds, err := dev.GroupDescs()
	if err != nil {
		return nil, err
	}
	l := &layout{gen: gen, image: filepath.Base(img), blockSize: sb.BlockSize, firstBlock: uint64(sb.FirstDataBlock),
		perGroup: uint64(sb.BlocksPerGroup), class: make([]byte, sb.BlocksCount)}
	for i := range l.class {
		l.class[i] = classFree
	}
	mark := func(start, count uint64, c byte) {
		for b := start; b < start+count && b < sb.BlocksCount; b++ {
			l.class[b] = c
		}
	}
	mark(0, l.firstBlock, classMeta) // the boot block of 1 KiB-block filesystems

	for _, gd := range gds {
		if gd.BlockBitmap == 0 || gd.Flags&ext4.BlockUninit != 0 {
			continue // no bitmap on disk: the group is free but for the metadata marked below
		}
		bm, err := dev.ReadBlock(gd.BlockBitmap)
		if err != nil {
			return nil, err
		}
		start := l.groupStart(gd.Group)
		for i := uint64(0); i < l.perGroup && start+i < sb.BlocksCount && i/8 < uint64(len(bm)); i++ {
			if bm[i/8]&(1<<(i%8)) != 0 {
				l.class[start+i] = classUsed
			}
		}
	}

	gdtBlocks := (uint64(sb.GroupCount)*uint64(sb.DescSize) + uint64(sb.BlockSize) - 1) / uint64(sb.BlockSize)
	tableBlocks := (uint64(sb.InodesPerGroup)*uint64(sb.InodeSize) + uint64(sb.BlockSize) - 1) / uint64(sb.BlockSize)
	if in, err := dev.ReadInode(sb.JournalInum, gds); err == nil && sb.JournalInum != 0 {
		if exts, err := dev.Extents(in); err == nil {
			for _, x := range exts {
				mark(x.Physical, uint64(x.Length), classJournal)
			}
		}
	}
	for _, gd := range gds {
		mark(gd.InodeTable, tableBlocks, classInodes)
	}
	for _, gd := range gds {
		// shortcut: sparse_super2 (two chosen backup groups) is not handled; add it if mke2fs ever makes it the default.
		if sb.FeatureROCompat&ext4.ROCompatSparseSuper == 0 || hasBackup(gd.Group) {
			mark(l.groupStart(gd.Group), 1+gdtBlocks+uint64(sb.ReservedGDT), classMeta)
		}
		mark(gd.BlockBitmap, 1, classMeta)
		mark(gd.InodeBitmap, 1, classMeta)
	}
	return l, nil
}

// hasBackup: with sparse_super, groups 0, 1 and the powers of 3, 5 and 7 hold a superblock copy.
func hasBackup(g uint32) bool {
	if g <= 1 {
		return true
	}
	for _, p := range []uint32{3, 5, 7} {
		n := g
		for n%p == 0 {
			n /= p
		}
		if n == 1 {
			return true
		}
	}
	return false
}

func (l *layout) groupStart(g uint32) uint64 { return l.firstBlock + uint64(g)*l.perGroup }

// perCell is the number of blocks in a cell when the map has at most n cells.
func (l *layout) perCell(n int) uint64 {
	return max(1, (uint64(len(l.class))+uint64(n)-1)/uint64(n))
}

// diskMap draws the layout with at most n cells. A cell with any metadata,
// inode-table or journal block shows that (in this order); otherwise it is in
// use if at least half of its blocks are.
func (l *layout) diskMap(n int) DiskMap {
	total, per := uint64(len(l.class)), l.perCell(n)
	m := DiskMap{Generation: l.gen, Image: l.image, TotalBlocks: total, BlockSize: l.blockSize, BlocksPerCell: per, BlocksPerGroup: l.perGroup}
	cells := make([]byte, 0, n)
	for b := uint64(0); b < total; b += per {
		var count [256]int
		part := l.class[b:min(b+per, total)]
		for _, c := range part {
			count[c]++
		}
		c := byte(classFree)
		switch {
		case count[classMeta] > 0:
			c = classMeta
		case count[classInodes] > 0:
			c = classInodes
		case count[classJournal] > 0:
			c = classJournal
		case count[classUsed]*2 >= len(part):
			c = classUsed
		}
		cells = append(cells, c)
	}
	m.Cells = string(cells)
	for g := uint32(0); l.groupStart(g) < total; g++ {
		m.Groups = append(m.Groups, GroupSpan{l.groupStart(g) / per, (min(l.groupStart(g+1), total) - 1) / per})
	}
	return m
}

// cellsOf returns the cells that the ranges touch, each once, in range order.
func (l *layout) cellsOf(ranges [][2]uint64, per uint64) []int {
	out, seen := []int{}, map[uint64]bool{}
	for _, r := range ranges {
		if r[1] == 0 {
			continue
		}
		for c := r[0] / per; c <= (r[0]+r[1]-1)/per; c++ {
			if !seen[c] {
				seen[c] = true
				out = append(out, int(c))
			}
		}
	}
	return out
}

// allocated returns the parts of ranges whose blocks are in use now.
func (l *layout) allocated(ranges [][2]uint64) [][2]uint64 {
	out := [][2]uint64{}
	for _, r := range ranges {
		for b := r[0]; b < r[0]+r[1] && b < uint64(len(l.class)); b++ {
			if l.class[b] == classFree {
				continue
			}
			if n := len(out); n > 0 && out[n-1][0]+out[n-1][1] == b {
				out[n-1][1]++
			} else {
				out = append(out, [2]uint64{b, 1})
			}
		}
	}
	return out
}

// DiskMap returns the map of the disk as it is now, with at most n cells. A
// running scan holds the disk mutex, so its own layout is used then.
func (r *Recovery) DiskMap(ctx context.Context, n int) (DiskMap, error) {
	n = min(max(n, minCells), maxCells)
	r.mu.Lock()
	var run *scan
	for _, s := range r.scans {
		if !s.finished() {
			run = s
		}
	}
	r.mu.Unlock()
	if run != nil {
		select {
		case <-run.ready:
		case <-run.done:
		case <-ctx.Done():
			return DiskMap{}, ctx.Err()
		}
	}
	r.layoutMu.Lock()
	l := r.layout
	r.layoutMu.Unlock()
	if l != nil && l.gen == r.fs.Generation() {
		return l.diskMap(n), nil
	}
	err := r.fs.WithLock(func(img string, gen uint64) error {
		dev, err := ext4.Open(img)
		if err != nil {
			return err
		}
		defer dev.Close()
		l, err = r.loadLayout(dev, img, gen)
		return err
	})
	if err != nil {
		return DiskMap{}, err
	}
	return l.diskMap(n), nil
}

// loadLayout returns the cached layout of this generation, or reads and caches it.
func (r *Recovery) loadLayout(dev *ext4.Device, img string, gen uint64) (*layout, error) {
	r.layoutMu.Lock()
	defer r.layoutMu.Unlock()
	if r.layout != nil && r.layout.gen == gen {
		return r.layout, nil
	}
	l, err := readLayout(dev, img, gen)
	if err != nil {
		return nil, errors.Join(errors.New("cannot read the disk layout"), err)
	}
	r.layout = l
	return l, nil
}

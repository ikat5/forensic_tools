// Package ext4 reads ext4 on-disk structures straight from a raw image or
// block device. It deliberately bypasses the operating system's filesystem
// layer, which is what lets it see structures the kernel treats as deleted.
//
// This package is the consolidation of the six learning steps:
//
//	Step 1  Superblock       -> Superblock, Open
//	Step 2  Group descriptor -> GroupDescs, InodeTableOf
//	Step 3  Inode            -> ReadInode, Inode fields
//	Step 4  Extent tree      -> Extents (recursive walk)
//	Step 5  File data        -> ReadFileData
package ext4

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

// On-disk constants.
const (
	SuperblockOffset = 1024
	SuperblockSize   = 1024
	Ext4Magic        = 0xEF53
	ExtentMagic      = 0xF30A

	FlagExtents = 0x80000 // EXT4_EXTENTS_FL in i_flags

	ModeTypeMask = 0xF000
	ModeRegular  = 0x8000
	ModeDir      = 0x4000
	ModeSymlink  = 0xA000

	Incompat64Bit       = 0x80 // s_feature_incompat: 64-bit fields present
	ROCompatSparseSuper = 0x1  // s_feature_ro_compat: only some groups hold backup superblocks
	BlockUninit         = 0x2  // bg_flags: the block bitmap on disk was never written
)

var le = binary.LittleEndian

// Device is a read-only view of an ext4 image or block device.
type Device struct {
	r    io.ReaderAt
	f    *os.File // what Close closes; nil if the caller owns r
	Size int64
	SB   *Superblock
}

// Open opens the target strictly read-only. Forensic work must never alter the
// evidence, so O_RDONLY here is a hard rule, not a preference.
func Open(path string) (*Device, error) {
	f, err := os.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	size := st.Size()
	if size == 0 { // block devices report size 0 from Stat; seek to the end
		if end, err := f.Seek(0, 2); err == nil {
			size = end
		}
	}
	d, err := New(f, size)
	if err != nil {
		f.Close()
		return nil, err
	}
	d.f = f
	return d, nil
}

// New reads a filesystem of size bytes from r. The caller keeps r open while
// it uses the Device and closes it afterwards.
func New(r io.ReaderAt, size int64) (*Device, error) {
	d := &Device{r: r, Size: size}
	sb, err := d.readSuperblock()
	if err != nil {
		return nil, err
	}
	d.SB = sb
	return d, nil
}

// Close closes what Open opened.
func (d *Device) Close() error {
	if d.f == nil {
		return nil
	}
	return d.f.Close()
}

// ReadAt reads n bytes at an absolute byte offset, clamped to the device size.
func (d *Device) ReadAt(off int64, n int) ([]byte, error) {
	if off < 0 || n <= 0 || off >= d.Size {
		return nil, fmt.Errorf("read out of range: off=%d n=%d size=%d", off, n, d.Size)
	}
	if off+int64(n) > d.Size {
		n = int(d.Size - off)
	}
	buf := make([]byte, n)
	if _, err := d.r.ReadAt(buf, off); err != nil {
		return nil, err
	}
	return buf, nil
}

// ReadBlock reads one filesystem block by its block number.
func (d *Device) ReadBlock(block uint64) ([]byte, error) {
	bs := int64(d.SB.BlockSize)
	return d.ReadAt(int64(block)*bs, int(bs))
}

// -------------------------------------------------------------- Step 1: SB

// Superblock holds the parameters every later calculation depends on.
type Superblock struct {
	InodesCount     uint32
	BlocksCount     uint64
	FirstDataBlock  uint32
	BlockSize       uint32
	BlocksPerGroup  uint32
	InodesPerGroup  uint32
	InodeSize       uint16
	FeatureIncompat uint32
	FeatureROCompat uint32
	ReservedGDT     uint16 // blocks kept after each group descriptor table for growing
	JournalInum     uint32
	DescSize        uint16
	GroupCount      uint32
}

func (sb *Superblock) Is64Bit() bool { return sb.FeatureIncompat&Incompat64Bit != 0 }

func (d *Device) readSuperblock() (*Superblock, error) {
	b, err := d.ReadAt(SuperblockOffset, SuperblockSize)
	if err != nil {
		return nil, err
	}
	if le.Uint16(b[0x38:]) != Ext4Magic {
		return nil, errors.New("ext4 magic 0xEF53 not found at byte 1080; not an ext2/3/4 image")
	}
	sb := &Superblock{
		InodesCount:     le.Uint32(b[0x00:]),
		FirstDataBlock:  le.Uint32(b[0x14:]),
		BlocksPerGroup:  le.Uint32(b[0x20:]),
		InodesPerGroup:  le.Uint32(b[0x28:]),
		InodeSize:       le.Uint16(b[0x58:]),
		FeatureIncompat: le.Uint32(b[0x60:]),
		FeatureROCompat: le.Uint32(b[0x64:]),
		ReservedGDT:     le.Uint16(b[0xCE:]),
		JournalInum:     le.Uint32(b[0xE0:]),
		DescSize:        le.Uint16(b[0xFE:]),
	}
	// Block size is stored as a shift: 2^(10 + s_log_block_size).
	sb.BlockSize = 1024 << le.Uint32(b[0x18:])
	sb.BlocksCount = uint64(le.Uint32(b[0x04:]))
	if sb.Is64Bit() {
		sb.BlocksCount |= uint64(le.Uint32(b[0x150:])) << 32
	}
	if sb.InodeSize == 0 {
		sb.InodeSize = 128
	}
	if !sb.Is64Bit() || sb.DescSize == 0 {
		sb.DescSize = 32
	}
	if sb.BlocksPerGroup == 0 || sb.InodesPerGroup == 0 {
		return nil, errors.New("corrupt superblock: zero blocks/inodes per group")
	}
	sb.GroupCount = uint32((sb.BlocksCount - uint64(sb.FirstDataBlock) +
		uint64(sb.BlocksPerGroup) - 1) / uint64(sb.BlocksPerGroup))
	return sb, nil
}

// --------------------------------------------------- Step 2: group desc

// GroupDesc records where one block group keeps its inode table and bitmaps.
type GroupDesc struct {
	Group       uint32
	InodeTable  uint64
	BlockBitmap uint64
	InodeBitmap uint64
	Flags       uint16
}

// GroupDescs reads the group descriptor table, which sits in the block right
// after the superblock (block 2 when the block size is 1 KiB).
func (d *Device) GroupDescs() ([]GroupDesc, error) {
	sb := d.SB
	gdBlock := uint64(1)
	if sb.BlockSize == 1024 {
		gdBlock = 2
	}
	raw, err := d.ReadAt(int64(gdBlock)*int64(sb.BlockSize),
		int(sb.GroupCount)*int(sb.DescSize))
	if err != nil {
		return nil, err
	}
	out := make([]GroupDesc, 0, sb.GroupCount)
	for g := uint32(0); g < sb.GroupCount; g++ {
		o := int(g) * int(sb.DescSize)
		if o+32 > len(raw) {
			break
		}
		field := func(lo, hi int) uint64 {
			v := uint64(le.Uint32(raw[o+lo:]))
			if sb.Is64Bit() && sb.DescSize >= 64 && o+hi+4 <= len(raw) {
				v |= uint64(le.Uint32(raw[o+hi:])) << 32
			}
			return v
		}
		out = append(out, GroupDesc{Group: g, BlockBitmap: field(0x00, 0x20), InodeBitmap: field(0x04, 0x24),
			InodeTable: field(0x08, 0x28), Flags: le.Uint16(raw[o+0x12:])})
	}
	return out, nil
}

// InodeTableOf returns the inode-table start block for one group.
func (d *Device) InodeTableOf(gds []GroupDesc, group uint32) (uint64, error) {
	if int(group) >= len(gds) {
		return 0, fmt.Errorf("group %d out of range", group)
	}
	return gds[group].InodeTable, nil
}

// ----------------------------------------------------------- Step 3: inode

// Inode is the subset of the on-disk inode this tool needs.
type Inode struct {
	Num        uint32
	Mode       uint16
	SizeLo     uint32
	SizeHigh   uint32
	Atime      uint32
	Ctime      uint32
	Mtime      uint32
	Dtime      uint32
	LinksCount uint16
	BlocksLo   uint32
	Flags      uint32
	Block      [60]byte // extent tree root, or legacy block map
}

// ParseInode decodes a raw inode record.
func ParseInode(num uint32, raw []byte) *Inode {
	if len(raw) < 0x70 {
		return nil
	}
	in := &Inode{
		Num:        num,
		Mode:       le.Uint16(raw[0x00:]),
		SizeLo:     le.Uint32(raw[0x04:]),
		Atime:      le.Uint32(raw[0x08:]),
		Ctime:      le.Uint32(raw[0x0C:]),
		Mtime:      le.Uint32(raw[0x10:]),
		Dtime:      le.Uint32(raw[0x14:]),
		LinksCount: le.Uint16(raw[0x1A:]),
		BlocksLo:   le.Uint32(raw[0x1C:]),
		Flags:      le.Uint32(raw[0x20:]),
		SizeHigh:   le.Uint32(raw[0x6C:]),
	}
	copy(in.Block[:], raw[0x28:0x64])
	return in
}

// Size returns the full 64-bit file size.
func (i *Inode) Size() uint64 { return uint64(i.SizeHigh)<<32 | uint64(i.SizeLo) }

// IsDeleted is the classic deleted-file signature: a deletion time was set and
// no directory entry links to the inode any more.
func (i *Inode) IsDeleted() bool { return i.Dtime != 0 && i.LinksCount == 0 }

// InUse reports a live, linked file.
func (i *Inode) InUse() bool { return i.LinksCount > 0 && i.Dtime == 0 }

func (i *Inode) IsRegular() bool   { return i.Mode&ModeTypeMask == ModeRegular }
func (i *Inode) IsDir() bool       { return i.Mode&ModeTypeMask == ModeDir }
func (i *Inode) UsesExtents() bool { return i.Flags&FlagExtents != 0 }

// HasExtentTree reports that the inode still carries a usable extent root. A
// normal ext4 delete zeroes this out, which is exactly when the journal pass
// becomes necessary.
func (i *Inode) HasExtentTree() bool {
	if !i.UsesExtents() || len(i.Block) < 12 {
		return false
	}
	return le.Uint16(i.Block[0:]) == ExtentMagic && le.Uint16(i.Block[2:]) > 0
}

// PlausibleFile filters out unused or non-file inode slots.
func (i *Inode) PlausibleFile() bool {
	return i.IsRegular() && i.Mode != 0 && i.Size() > 0
}

// InodeOffset computes the byte offset of an inode inside the image.
func (d *Device) InodeOffset(num uint32, gds []GroupDesc) (int64, error) {
	if num == 0 {
		return 0, errors.New("inode 0 does not exist")
	}
	sb := d.SB
	group := (num - 1) / sb.InodesPerGroup
	index := (num - 1) % sb.InodesPerGroup
	table, err := d.InodeTableOf(gds, group)
	if err != nil {
		return 0, err
	}
	return int64(table)*int64(sb.BlockSize) + int64(index)*int64(sb.InodeSize), nil
}

// ReadInode loads one inode by number.
func (d *Device) ReadInode(num uint32, gds []GroupDesc) (*Inode, error) {
	off, err := d.InodeOffset(num, gds)
	if err != nil {
		return nil, err
	}
	raw, err := d.ReadAt(off, int(d.SB.InodeSize))
	if err != nil {
		return nil, err
	}
	in := ParseInode(num, raw)
	if in == nil {
		return nil, errors.New("short inode read")
	}
	return in, nil
}

// ------------------------------------------------------ Step 4: extents

// Extent maps a run of logical file blocks onto contiguous physical blocks.
type Extent struct {
	Logical   uint32
	Length    uint16
	Physical  uint64
	Unwritten bool
}

type extentHeader struct {
	Magic, Entries, Max, Depth uint16
}

func parseExtentHeader(b []byte) (extentHeader, bool) {
	if len(b) < 12 {
		return extentHeader{}, false
	}
	h := extentHeader{le.Uint16(b[0:]), le.Uint16(b[2:]), le.Uint16(b[4:]), le.Uint16(b[6:])}
	if h.Magic != ExtentMagic || h.Depth > 5 || h.Entries > h.Max {
		return h, false
	}
	return h, true
}

// Extents walks the extent tree rooted in an inode. When the tree is deeper
// than the 60 bytes inside the inode, it follows index nodes into other blocks
// and parses them the same way (this is what makes big, scattered files work).
func (d *Device) Extents(in *Inode) ([]Extent, error) {
	if !in.UsesExtents() {
		return nil, errors.New("inode uses a legacy block map, not extents")
	}
	return d.walkExtents(in.Block[:], 0, map[uint64]bool{})
}

func (d *Device) walkExtents(node []byte, depth int, seen map[uint64]bool) ([]Extent, error) {
	if depth > 5 {
		return nil, errors.New("extent tree too deep (corrupt)")
	}
	h, ok := parseExtentHeader(node)
	if !ok {
		return nil, errors.New("bad extent header")
	}
	var out []Extent
	body := node[12:]
	for e := 0; e < int(h.Entries); e++ {
		o := e * 12
		if o+12 > len(body) {
			break
		}
		rec := body[o : o+12]
		if h.Depth == 0 {
			length := le.Uint16(rec[4:])
			ex := Extent{
				Logical:  le.Uint32(rec[0:]),
				Physical: uint64(le.Uint16(rec[6:]))<<32 | uint64(le.Uint32(rec[8:])),
			}
			if length > 32768 { // top bit marks an unwritten (preallocated) run
				ex.Length, ex.Unwritten = length-32768, true
			} else {
				ex.Length = length
			}
			if ex.Length > 0 && ex.Physical < d.SB.BlocksCount {
				out = append(out, ex)
			}
			continue
		}
		child := uint64(le.Uint16(rec[8:]))<<32 | uint64(le.Uint32(rec[4:]))
		if child == 0 || child >= d.SB.BlocksCount || seen[child] {
			continue // guard against loops in a damaged tree
		}
		seen[child] = true
		blk, err := d.ReadBlock(child)
		if err != nil {
			continue
		}
		sub, err := d.walkExtents(blk, depth+1, seen)
		if err != nil {
			continue
		}
		out = append(out, sub...)
	}
	return out, nil
}

// ------------------------------------------------------- Step 5: read data

const maxFileGuard = 4 << 30 // 4 GiB ceiling so a corrupt size cannot exhaust RAM

// ReadFileData reassembles file content from an extent list, honouring the
// recorded size and trimming the partly-used final block.
func (d *Device) ReadFileData(exts []Extent, size uint64) ([]byte, error) {
	if size == 0 {
		return nil, errors.New("zero-length file")
	}
	if size > maxFileGuard {
		size = maxFileGuard
	}
	bs := uint64(d.SB.BlockSize)
	buf := make([]byte, size)
	for _, ex := range exts {
		if ex.Unwritten {
			continue // a hole: leave zeros
		}
		for k := uint16(0); k < ex.Length; k++ {
			fileOff := (uint64(ex.Logical) + uint64(k)) * bs
			if fileOff >= size {
				break
			}
			blk, err := d.ReadBlock(ex.Physical + uint64(k))
			if err != nil {
				continue
			}
			n := bs
			if fileOff+n > size {
				n = size - fileOff // trim the final, partly-used block
			}
			copy(buf[fileOff:fileOff+n], blk[:n])
		}
	}
	return buf, nil
}

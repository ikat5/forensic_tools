// Package journal reads the ext4 journal (jbd2) to recover older, intact
// copies of inode-table blocks. When ext4 deletes a file it wipes the extent
// pointers out of the live inode, but a previous version of that same
// inode-table block often still sits in the journal. That older copy is the
// "ghost map" that reveals where the file's data was.
//
// WARNING: every field in jbd2 is big-endian, the opposite of ext4 itself.
package journal

import (
	"encoding/binary"
	"errors"

	"recovery-lab/internal/ext4"
)

const (
	Magic = 0xC03B3998

	TypeDescriptor   = 1
	TypeCommit       = 2
	TypeSuperblockV1 = 3
	TypeSuperblockV2 = 4

	FeatureRevoke = 0x1
	Feature64Bit  = 0x2
	FeatureCsumV2 = 0x8
	FeatureCsumV3 = 0x10

	TagEscaped  = 0x1
	TagSameUUID = 0x2
	TagLast     = 0x8
)

var be = binary.BigEndian

// Journal holds the decoded journal and the physical block list of its file.
type Journal struct {
	dev       *ext4.Device
	blocks    []uint64
	BlockSize uint32
	Sequence  uint32
	Incompat  uint32

	// OnRead, if set, is called before journal block i (filesystem block
	// fsBlock) is read. Returning false refuses the read, which ends a scan early.
	OnRead func(i int, fsBlock uint64) bool
}

func (j *Journal) has(f uint32) bool { return j.Incompat&f != 0 }

// Open locates the journal (normally inode 8) and reads its superblock.
func Open(dev *ext4.Device, gds []ext4.GroupDesc) (*Journal, error) {
	inum := dev.SB.JournalInum
	if inum == 0 {
		return nil, errors.New("filesystem has no internal journal")
	}
	in, err := dev.ReadInode(inum, gds)
	if err != nil {
		return nil, err
	}
	if !in.UsesExtents() {
		return nil, errors.New("journal inode uses a legacy block map (unsupported)")
	}
	exts, err := dev.Extents(in)
	if err != nil {
		return nil, err
	}
	var blocks []uint64
	for _, ex := range exts {
		for k := uint16(0); k < ex.Length; k++ {
			blocks = append(blocks, ex.Physical+uint64(k))
		}
	}
	if len(blocks) == 0 {
		return nil, errors.New("journal has no blocks")
	}
	j := &Journal{dev: dev, blocks: blocks}

	head, err := dev.ReadBlock(blocks[0])
	if err != nil {
		return nil, err
	}
	if len(head) < 0x2C || be.Uint32(head[0:]) != Magic {
		return nil, errors.New("journal superblock magic not found")
	}
	switch be.Uint32(head[4:]) {
	case TypeSuperblockV1, TypeSuperblockV2:
	default:
		return nil, errors.New("first journal block is not a superblock")
	}
	j.BlockSize = be.Uint32(head[0x0C:])
	j.Sequence = be.Uint32(head[0x18:])
	j.Incompat = be.Uint32(head[0x28:])
	if j.BlockSize == 0 {
		j.BlockSize = dev.SB.BlockSize
	}
	return j, nil
}

// NumBlocks reports how many blocks the journal occupies.
func (j *Journal) NumBlocks() int { return len(j.blocks) }

func (j *Journal) readJBlock(i int) ([]byte, error) {
	if i < 0 || i >= len(j.blocks) {
		return nil, errors.New("journal block index out of range")
	}
	if j.OnRead != nil && !j.OnRead(i, j.blocks[i]) {
		return nil, errors.New("journal scan stopped")
	}
	return j.dev.ReadBlock(j.blocks[i])
}

// tagSize returns the on-disk size of one descriptor tag for this journal.
func (j *Journal) tagSize(flags uint32) int {
	var n int
	if j.has(FeatureCsumV3) {
		n = 16
	} else {
		n = 8
		if j.has(Feature64Bit) {
			n += 4
		}
	}
	if flags&TagSameUUID == 0 {
		n += 16 // a full UUID follows the tag
	}
	return n
}

func (j *Journal) parseTag(b []byte) (block uint64, flags uint32, size int, ok bool) {
	if j.has(FeatureCsumV3) {
		if len(b) < 16 {
			return 0, 0, 0, false
		}
		block = uint64(be.Uint32(b[0:]))
		flags = be.Uint32(b[4:])
		if j.has(Feature64Bit) {
			block |= uint64(be.Uint32(b[8:])) << 32
		}
	} else {
		if len(b) < 8 {
			return 0, 0, 0, false
		}
		block = uint64(be.Uint32(b[0:]))
		flags = uint32(be.Uint16(b[6:]))
		if j.has(Feature64Bit) {
			if len(b) < 12 {
				return 0, 0, 0, false
			}
			block |= uint64(be.Uint32(b[8:])) << 32
		}
	}
	return block, flags, j.tagSize(flags), true
}

// Version is one historical copy of a filesystem block found in the journal.
type Version struct {
	FSBlock  uint64
	Sequence uint32
	Data     []byte
	Block    uint64 // where in the filesystem this copy sits (a block of the journal)
}

// Scan walks the journal and returns every recorded copy of the filesystem
// blocks named by want (nil means all). Newer copies come later in the slice.
func (j *Journal) Scan(want map[uint64]bool) ([]Version, error) {
	var out []Version
	n := len(j.blocks)
	for i := 1; i < n; i++ { // block 0 is the journal superblock
		blk, err := j.readJBlock(i)
		if err != nil || len(blk) < 12 || be.Uint32(blk[0:]) != Magic {
			continue
		}
		if be.Uint32(blk[4:]) != TypeDescriptor {
			continue
		}
		seq := be.Uint32(blk[8:])
		limit := len(blk)
		if j.has(FeatureCsumV2) || j.has(FeatureCsumV3) {
			limit -= 4 // trailing block checksum
		}
		off := 12
		dataIdx := i + 1
		for off < limit {
			fsBlock, flags, tsz, ok := j.parseTag(blk[off:limit])
			if !ok || tsz <= 0 {
				break
			}
			off += tsz
			if dataIdx >= n {
				break
			}
			if want == nil || want[fsBlock] {
				if data, err := j.readJBlock(dataIdx); err == nil {
					cp := make([]byte, len(data))
					copy(cp, data)
					if flags&TagEscaped != 0 && len(cp) >= 4 {
						be.PutUint32(cp[0:], Magic) // restore an escaped block
					}
					out = append(out, Version{fsBlock, seq, cp, j.blocks[dataIdx]})
				}
			}
			dataIdx++
			if flags&TagLast != 0 {
				break
			}
		}
		if dataIdx > i+1 {
			i = dataIdx - 1 // skip past the data blocks we just consumed
		}
	}
	return out, nil
}

// InodeTableMap maps every inode-table block to the first inode number stored
// in it, so a recovered block can be sliced back into individual inodes.
func InodeTableMap(dev *ext4.Device, gds []ext4.GroupDesc) map[uint64]uint32 {
	sb := dev.SB
	perBlock := sb.BlockSize / uint32(sb.InodeSize)
	blocksPerGroup := (sb.InodesPerGroup + perBlock - 1) / perBlock
	m := make(map[uint64]uint32)
	for _, gd := range gds {
		if gd.InodeTable == 0 {
			continue
		}
		for b := uint32(0); b < blocksPerGroup; b++ {
			first := gd.Group*sb.InodesPerGroup + b*perBlock + 1
			m[gd.InodeTable+uint64(b)] = first
		}
	}
	return m
}

// GhostInode is an inode recovered from journal history.
type GhostInode struct {
	Inode    *ext4.Inode
	Sequence uint32
	Block    uint64 // the journal block that held this copy
}

// RecoverInodes scans journal history for older inode-table blocks and returns
// every inode version that still carries a usable extent tree.
func (j *Journal) RecoverInodes(dev *ext4.Device, gds []ext4.GroupDesc) ([]GhostInode, error) {
	tableMap := InodeTableMap(dev, gds)
	want := make(map[uint64]bool, len(tableMap))
	for b := range tableMap {
		want[b] = true
	}
	versions, err := j.Scan(want)
	if err != nil {
		return nil, err
	}
	isz := int(dev.SB.InodeSize)
	var out []GhostInode
	for _, v := range versions {
		first, ok := tableMap[v.FSBlock]
		if !ok {
			continue
		}
		for off := 0; off+isz <= len(v.Data); off += isz {
			num := first + uint32(off/isz)
			in := ext4.ParseInode(num, v.Data[off:off+isz])
			if in == nil || !in.PlausibleFile() || !in.HasExtentTree() {
				continue
			}
			out = append(out, GhostInode{in, v.Sequence, v.Block})
		}
	}
	return out, nil
}

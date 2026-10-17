// Package carver recovers files by scanning the raw device for known magic
// signatures. It needs no filesystem metadata at all, so it still works when
// both the inode and the journal are gone. It is the weakest but most robust
// pass, and assumes files are laid out contiguously.
package carver

import (
	"bytes"

	"recovery-lab/internal/ext4"
	"recovery-lab/internal/filetypes"
)

// Hit is one carved file found in free/unstructured space.
type Hit struct {
	Offset int64
	Block  uint64
	Data   []byte
	Match  filetypes.Match
}

// Scan walks the device block by block and carves any file whose signature is
// in the requested filter. skip(block) lets the caller exclude blocks already
// claimed by the inode/journal passes, so the same data is not reported twice.
// found is called for each hit; returning false stops the scan.
func Scan(dev *ext4.Device, filter []filetypes.Category, skip func(uint64) bool, found func(Hit) bool) {
	sigs := filetypes.SignaturesFor(filter)
	if len(sigs) == 0 {
		return
	}
	bs := int64(dev.SB.BlockSize)
	for off := int64(0); off < dev.Size; off += bs {
		block := uint64(off / bs)
		if skip != nil && skip(block) {
			continue
		}
		head, err := dev.ReadAt(off, int(bs))
		if err != nil {
			return
		}
		for _, s := range sigs {
			end := s.Offset + len(s.Magic)
			if end > len(head) || !bytes.Equal(head[s.Offset:end], s.Magic) {
				continue
			}
			data := carveOne(dev, off, s)
			if len(data) == 0 {
				continue
			}
			m := filetypes.Identify(data)
			if !filetypes.Wanted(filter, m.Category) {
				continue
			}
			if !found(Hit{Offset: off, Block: block, Data: data, Match: m}) {
				return
			}
			break // one signature per block is enough
		}
	}
}

// carveOne extracts a single file starting at off. For formats with a footer
// it stops at the footer. For footerless formats it keeps a modest bounded
// prefix, because without structural parsing there is no reliable end marker
// and grabbing the format's whole MaxSize would just capture unrelated data.
func carveOne(dev *ext4.Device, off int64, s filetypes.Signature) []byte {
	if len(s.Footer) > 0 {
		max := s.MaxSize
		if max <= 0 || max > 64<<20 {
			max = 64 << 20
		}
		if off+max > dev.Size {
			max = dev.Size - off
		}
		buf, err := dev.ReadAt(off, int(max))
		if err != nil || len(buf) == 0 {
			return nil
		}
		// search only a little past the magic for the footer
		if idx := bytes.Index(buf, s.Footer); idx >= 0 {
			return buf[:idx+len(s.Footer)]
		}
		// no footer found: likely fragmented or overwritten; keep a small prefix
		if len(buf) > 1<<20 {
			return buf[:1<<20]
		}
		return buf
	}
	// footerless format: keep a small, fixed prefix rather than a huge slab of
	// whatever follows on disk. Real use should lean on the inode/journal passes
	// for these; carving is the last-resort net.
	const prefix = 1 << 20
	max := int64(prefix)
	if off+max > dev.Size {
		max = dev.Size - off
	}
	buf, err := dev.ReadAt(off, int(max))
	if err != nil {
		return nil
	}
	return buf
}

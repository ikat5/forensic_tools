package recovery

import (
	"path"
	"time"

	"recovery-lab/internal/scanner"
)

// Evidence shows how one item was recovered: where its index card (inode) and
// its pieces (blocks) were, and what its fingerprint was compared with.
type Evidence struct {
	FoundIn      string      `json:"foundIn"` // inode-table | journal | carving
	Inode        uint32      `json:"inode"`
	Group        int         `json:"group"`
	CardBlock    uint64      `json:"cardBlock"` // block that held the inode record; 0 when carved
	CardCell     int         `json:"cardCell"`  // its cell, -1 when carved
	DeletedAt    *time.Time  `json:"deletedAt"`
	NameFrom     string      `json:"nameFrom"`     // delete-log | dir-entry | generated
	OriginalPath string      `json:"originalPath"` // the folder, "" if unknown
	Extents      [][2]uint64 `json:"extents"`      // [first block, count], in file order
	Cells        []int       `json:"cells"`        // in a map of DefaultCells cells
	FirstBytes   string      `json:"firstBytes"`
	DetectedType string      `json:"detectedType"`
	SHA256       string      `json:"sha256"`
	UploadSHA256 *string     `json:"uploadSha256"` // the hash in the deleted log, null without an entry
	Status       string      `json:"status"`
	// OverwrittenCells are the cells with blocks of this file that a newer
	// file uses now; OverwrittenBlocks counts those blocks.
	OverwrittenCells  []int  `json:"overwrittenCells"`
	OverwrittenBlocks uint64 `json:"overwrittenBlocks"`
	// InUseBlocks counts blocks of a carved file that belong to an existing
	// file: carving reads used space too, so it can find files that are not lost.
	InUseBlocks uint64 `json:"inUseBlocks"`
}

var nameFrom = map[string]string{"log": "delete-log", "dirent": "dir-entry", "generated": "generated"}

func newEvidence(it Item, f scanner.FoundFile, v scanner.VerifyInfo, l *layout) *Evidence {
	per := l.perCell(DefaultCells)
	e := &Evidence{FoundIn: f.FoundIn, Inode: f.Inode, Group: f.Group, CardBlock: f.CardBlock, CardCell: -1,
		DeletedAt: it.DeletedAt, NameFrom: nameFrom[it.NameSource], Extents: f.Extents, Cells: l.cellsOf(f.Extents, per),
		FirstBytes: v.FirstBytes, DetectedType: v.Type, SHA256: it.SHA256, Status: it.Status, OverwrittenCells: []int{}}
	if it.OriginalPath != "" {
		e.OriginalPath = path.Dir(it.OriginalPath)
	}
	if it.uploadSHA != "" {
		e.UploadSHA256 = &it.uploadSHA
	}
	if f.CardBlock != 0 {
		e.CardCell = int(f.CardBlock / per)
	}
	used := l.allocated(f.Extents)
	var n uint64
	for _, r := range used {
		n += r[1]
	}
	if f.FoundIn == "carving" {
		e.InUseBlocks = n
	} else {
		e.OverwrittenCells, e.OverwrittenBlocks = l.cellsOf(used, per), n
	}
	return e
}

// newFoundInfo is the live "found" event of an item.
func newFoundInfo(it Item, f scanner.FoundFile, l *layout) *foundInfo {
	out := &foundInfo{SHA256: it.SHA256, Name: it.Name, Type: it.Type, Size: it.Size, Inode: f.Inode, Group: f.Group,
		FoundIn: f.FoundIn, CardBlock: f.CardBlock, Extents: f.Extents, Overwritten: [][2]uint64{}, Hidden: !visible(it, "all", false)}
	if f.FoundIn != "carving" {
		out.Overwritten = l.allocated(f.Extents)
	}
	return out
}

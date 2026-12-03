package scanner

import (
	"encoding/hex"
	"strings"
	"time"

	"recovery-lab/internal/report"
)

// Stages of a run, in order. A run only enters the stages its Options enable.
const (
	StageOpen    = "open"    // superblock, group descriptors, folder entries (names)
	StageInodes  = "inodes"  // the inode tables, looking for deleted inodes
	StageExtents = "extents" // the blocks those inodes point to
	StageJournal = "journal" // older inode copies in jbd2
	StageCarve   = "carve"   // file signatures
	StageVerify  = "verify"  // SHA-256 and first bytes of every result
	StageDone    = "done"
)

// Kinds of events.
const (
	KindStage    = "stage"    // a stage starts
	KindProgress = "progress" // at most 30 a second, plus one that closes each stage
	KindFound    = "found"    // a file was recovered; one per result
	KindVerify   = "verify"   // its checksum and type; one per result
	KindDone     = "done"     // the run ended without an error
)

// Event is one step of a run, as Options.Progress gets it.
type Event struct {
	Stage     string      `json:"stage"`
	Kind      string      `json:"-"`
	Done      uint64      `json:"done"` // progress inside the stage (inodes checked, journal blocks, …)
	Total     uint64      `json:"total"`
	Group     int         `json:"group"`            // block group being read, -1 if none
	Blocks    [][2]uint64 `json:"blocks,omitempty"` // [start, count] ranges read since the last progress event
	Found     *FoundFile  `json:"found,omitempty"`
	Verify    *VerifyInfo `json:"verify,omitempty"`
	Message   string      `json:"message,omitempty"` // technical log line
	ElapsedMs int64       `json:"elapsedMs,omitempty"`
}

// FoundFile says how a result was found and where its pieces are.
type FoundFile struct {
	Inode     uint32      `json:"inode"`
	Group     int         `json:"group"`     // block group of the inode (or of the first block, when carved)
	FoundIn   string      `json:"foundIn"`   // "inode-table" | "journal" | "carving"
	CardBlock uint64      `json:"cardBlock"` // the block that held the inode record; 0 when carved
	Extents   [][2]uint64 `json:"extents"`
	Name      string      `json:"name"`
	Type      string      `json:"type"`
	Size      uint64      `json:"size"`

	Result report.Result `json:"-"` // the result this event announces
}

// VerifyInfo is the fingerprint of one result.
type VerifyInfo struct {
	Inode      uint32 `json:"inode"`
	SHA256     string `json:"sha256"`
	FirstBytes string `json:"firstBytes"` // hex, up to 8 bytes
	Type       string `json:"type"`       // format detected from the content
}

func newVerifyInfo(r report.Result, data []byte) VerifyInfo {
	return VerifyInfo{Inode: r.Inode, SHA256: r.SHA256, Type: r.Format,
		FirstBytes: strings.ToUpper(hex.EncodeToString(data[:min(8, len(data))]))}
}

// minGap keeps progress events at 30 a second or fewer.
const minGap = time.Second / 30

// reporter sends events to fn. Progress is merged, never dropped: the ranges
// of skipped events travel with the next one. With a nil fn it does nothing.
type reporter struct {
	fn    func(Event)
	start time.Time
	last  time.Time
	stage string
	next  Event // progress not sent yet
	dirty bool
}

func (p *reporter) begin(stage, msg string) {
	if p.fn == nil {
		return
	}
	p.stage, p.last, p.next = stage, time.Time{}, Event{}
	p.fn(Event{Stage: stage, Kind: KindStage, Group: -1, Message: msg})
}

// tick notes progress; blocks are the ranges being read right now.
func (p *reporter) tick(done, total uint64, group int, blocks ...[2]uint64) {
	if p.fn == nil {
		return
	}
	p.next.Done, p.next.Total, p.next.Group, p.dirty = done, total, group, true
	for _, b := range blocks {
		if n := len(p.next.Blocks); n > 0 && p.next.Blocks[n-1][0]+p.next.Blocks[n-1][1] == b[0] {
			p.next.Blocks[n-1][1] += b[1]
		} else {
			p.next.Blocks = append(p.next.Blocks, b)
		}
	}
	if time.Since(p.last) >= minGap {
		p.flush("")
	}
}

func (p *reporter) flush(msg string) {
	if p.fn == nil || (!p.dirty && msg == "") {
		return
	}
	if !p.dirty {
		p.next.Group = -1
	}
	p.next.Stage, p.next.Kind, p.next.Message = p.stage, KindProgress, msg
	p.fn(p.next)
	// Done and Total stay, so a later message-only event repeats them.
	p.next.Blocks, p.dirty, p.last = nil, false, time.Now()
}

func (p *reporter) found(f FoundFile) {
	if p.fn == nil {
		return
	}
	p.flush("") // what was read before the find comes before it
	p.fn(Event{Stage: p.stage, Kind: KindFound, Group: f.Group, Found: &f})
}

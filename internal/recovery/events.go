package recovery

import (
	"encoding/json"
	"sync"

	"recovery-lab/internal/scanner"
)

// Event is one recorded step of a scan, ready for Server-Sent Events. Name is
// a scanner event kind (stage, progress, found, verify, done) or "error".
type Event struct {
	Name string
	Data []byte // JSON
}

// message is the JSON of an event: the engine's event, with the found file
// and its check in the words of the Recover page.
type message struct {
	scanner.Event
	Found  *foundInfo  `json:"found,omitempty"`
	Verify *verifyInfo `json:"verify,omitempty"`
}

// foundInfo is the "found" event of the UI. SHA256 is the key that its
// verify event and its result item share.
type foundInfo struct {
	SHA256      string      `json:"sha256"`
	Name        string      `json:"name"`
	Type        string      `json:"type"` // a Types key
	Size        int64       `json:"size"`
	Inode       uint32      `json:"inode"`
	Group       int         `json:"group"`
	FoundIn     string      `json:"foundIn"` // inode-table | journal | carving
	CardBlock   uint64      `json:"cardBlock"`
	Extents     [][2]uint64 `json:"extents"`
	Overwritten [][2]uint64 `json:"overwritten"` // parts of extents that now belong to a newer file
	Hidden      bool        `json:"hidden"`      // not a loss: it still exists on the disk, or was restored
}

type verifyInfo struct {
	scanner.VerifyInfo
	Status string `json:"status"` // identical | damaged | unknown
}

// Recording keeps every event of one scan, so that any number of readers,
// early or late, get the same sequence from the start.
type Recording struct {
	mu     sync.Mutex
	events []Event
	closed bool
	wait   chan struct{} // closed and replaced on every change
}

func newRecording() *Recording { return &Recording{wait: make(chan struct{})} }

func (r *Recording) add(name string, v any) {
	data, err := json.Marshal(v)
	if err != nil { // only structs of plain values get here
		panic(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, Event{name, data})
	close(r.wait)
	r.wait = make(chan struct{})
}

func (r *Recording) finish() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	close(r.wait)
	r.wait = make(chan struct{})
}

// From returns the events from index i on. When there are none yet, wait is
// closed as soon as there is something new. closed means no more will come.
func (r *Recording) From(i int) (events []Event, closed bool, wait <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	i = min(max(i, 0), len(r.events))
	return r.events[i:], r.closed, r.wait
}

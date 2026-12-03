package recovery

import (
	"context"
	"errors"
	"fmt"
	"os"

	"recovery-lab/internal/ext4"
	"recovery-lab/internal/scanner"
	"recovery-lab/internal/vfs"
)

// scan is one run of the engine, running or finished. It always covers every
// type; the type only filters its items.
type scan struct {
	id     string
	deep   bool
	ctx    context.Context
	cancel context.CancelFunc
	rec    *Recording
	ready  chan struct{} // closed when the disk layout is cached
	done   chan struct{} // closed at the end; the fields below are fixed then

	err   error
	gen   uint64
	end   scanner.Event // the engine's "done" event, with its elapsed time
	fs    FSInfo
	dir   string
	items []Item
}

func (s *scan) finished() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// Start begins a scan in the background and returns its id at once. If one
// for this disk state and deep flag is finished (cached) or running, its id is
// returned instead. Scans of older generations are dropped with their folders.
func (r *Recovery) Start(deep bool) (id string, cached bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	gen := r.fs.Generation()
	for id, s := range r.scans {
		switch {
		case !s.finished():
			if s.deep == deep && s.ctx.Err() == nil {
				return id, false
			}
		case s.err != nil || s.gen != gen:
			os.RemoveAll(s.dir)
			delete(r.scans, id)
		case s.deep == deep:
			return id, true
		}
	}
	s := &scan{id: "s_" + randHex(6), deep: deep, rec: newRecording(), ready: make(chan struct{}), done: make(chan struct{})}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	r.scans[s.id] = s
	go r.run(s)
	return s.id, false
}

// run scans and records. It closes s.done last.
func (r *Recovery) run(s *scan) {
	defer s.cancel()
	defer close(s.done)
	defer s.rec.finish()
	if s.err = r.scanDisk(s); s.err == nil {
		s.rec.add(scanner.KindDone, message{Event: s.end})
		return
	}
	if s.dir != "" {
		os.RemoveAll(s.dir)
	}
	code := "internal"
	if errors.Is(s.err, context.Canceled) {
		s.err, code = ErrCancelled, "cancelled"
	}
	s.rec.add("error", map[string]string{"error": s.err.Error(), "code": code})
}

// scanDisk runs the engine under the vfs mutex: inode + journal passes, plus
// carving when deep. Every event is recorded with the names and statuses the
// Recover page shows.
func (r *Recovery) scanDisk(s *scan) (err error) {
	defer func() { // no HTTP handler is above this goroutine to catch a panic on a corrupt disk
		if p := recover(); p != nil {
			err = fmt.Errorf("the scan failed: %v", p)
		}
	}()
	return r.fs.WithSnapshot(func(snap vfs.Snapshot) error {
		if err := s.ctx.Err(); err != nil {
			return err // cancelled while waiting for the disk
		}
		s.gen = snap.Gen
		var err error
		if s.dir, err = os.MkdirTemp("", fmt.Sprintf("recovery-lab-scan-%d-%v-", snap.Gen, s.deep)); err != nil {
			return err
		}
		dev, err := ext4.Open(snap.Image)
		if err != nil {
			return err
		}
		defer dev.Close()
		l, err := r.loadLayout(dev, snap.Image, snap.Gen)
		if err != nil {
			return err
		}
		close(s.ready)
		sb := dev.SB
		s.fs = FSInfo{BlockSize: sb.BlockSize, Blocks: sb.BlocksCount, Inodes: sb.InodesCount, InodeSize: sb.InodeSize,
			Groups: sb.GroupCount, JournalInode: sb.JournalInum}

		m := newMatcher(snap.Log, snap.Live, snap.Restored, uint64(sb.BlockSize))
		items, found := map[string]*Item{}, map[string]scanner.FoundFile{}
		progress := func(e scanner.Event) {
			msg := message{Event: e}
			switch e.Kind {
			case scanner.KindFound:
				it := m.item(e.Found.Result)
				items[it.SHA256], found[it.SHA256] = &it, *e.Found
				msg.Found = newFoundInfo(it, *e.Found, l)
				msg.Message = fmt.Sprintf("Found %s: inode %d, %s, %d extent(s)", it.Name, e.Found.Inode, e.Found.FoundIn, len(e.Found.Extents))
			case scanner.KindVerify:
				it := items[e.Verify.SHA256]
				it.Evidence = newEvidence(*it, found[it.SHA256], *e.Verify, l)
				msg.Verify = &verifyInfo{*e.Verify, it.Status}
				msg.Message = fmt.Sprintf("%s: SHA-256 %s… is %s", it.Name, it.SHA256[:12], it.Status)
			case scanner.KindDone:
				s.end = e // recorded by run, once the results can be asked for
				return
			}
			s.rec.add(e.Kind, msg)
		}
		sc, err := scanner.New(dev, scanner.Options{OutDir: s.dir, DoInode: true, DoJournal: true, DoCarve: s.deep,
			Progress: progress, Ctx: s.ctx})
		if err != nil {
			return err
		}
		results, err := sc.Run()
		if err != nil {
			return err
		}
		for _, x := range results {
			s.items = append(s.items, *items[x.SHA256])
		}
		sortItems(s.items)
		return nil
	})
}

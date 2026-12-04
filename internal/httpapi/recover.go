package httpapi

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"recovery-lab/internal/app"
	"recovery-lab/internal/recovery"
)

// The Recover routes: MASTER_PROMPT 7, with the streaming scan and the disk
// map of RECOVERY_UX_PROMPT 4.2 and 4.3.

func (s *server) recoverTypes(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	counts, err := s.Recover.TypeCounts(q.Get("deep") == "1", q.Get("showExisting") == "1")
	if err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	WriteJSON(w, counts)
}

func (s *server) recoverSources(w http.ResponseWriter, _ *http.Request) {
	WriteJSON(w, s.Recover.Disks())
}

// recoverDiskMap draws the disk as ?cells= cells (576 if not given).
func (s *server) recoverDiskMap(w http.ResponseWriter, r *http.Request) {
	n := recovery.DefaultCells
	if q := r.URL.Query().Get("cells"); q != "" {
		var err error
		if n, err = strconv.Atoi(q); err != nil {
			WriteErr(w, r, app.BadRequest("cells must be a number"), nil)
			return
		}
	}
	m, err := s.Recover.DiskMap(r.Context(), n)
	if err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	WriteJSON(w, m)
}

// recoverScan starts a scan in the background, or returns the finished one of
// this disk state. The scan always covers every type: the type in the request
// is only checked, the UI uses it to choose what to highlight.
func (s *server) recoverScan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Type string `json:"type"`
		Deep bool   `json:"deep"`
	}
	if err := Decode(w, r, &req); err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	if req.Type != "" && !recovery.ValidType(req.Type) {
		WriteErr(w, r, fmt.Errorf("%w: %q", recovery.ErrUnknownType, req.Type), nil)
		return
	}
	id, cached := s.Recover.Start(req.Deep)
	writeJSONStatus(w, http.StatusAccepted, map[string]any{"scanId": id, "cached": cached})
}

// pingEvery keeps an idle event stream open through proxies.
const pingEvery = 15 * time.Second

// recoverEvents streams the recorded events of a scan as Server-Sent Events:
// the whole sequence from the start, then live until the scan ends. A browser
// that reconnects sends Last-Event-ID and gets only the rest.
func (s *server) recoverEvents(w http.ResponseWriter, r *http.Request) {
	rec, err := s.Recover.Recording(r.PathValue("id"))
	if err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	next := 0
	if last, err := strconv.Atoi(r.Header.Get("Last-Event-ID")); err == nil {
		next = last + 1
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	out := http.NewResponseController(w)
	ping := time.NewTicker(pingEvery)
	defer ping.Stop()
	for {
		events, closed, wait := rec.From(next)
		for _, e := range events {
			if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", next, e.Name, e.Data); err != nil {
				return
			}
			next++
			if err := out.Flush(); err != nil {
				return
			}
		}
		if closed {
			return // From returns everything up to the end in the call that says closed
		}
		select {
		case <-wait:
		case <-r.Context().Done():
			return
		case <-ping.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil || out.Flush() != nil {
				return
			}
		}
	}
}

func (s *server) recoverCancel(w http.ResponseWriter, r *http.Request) {
	if err := s.Recover.Cancel(r.PathValue("id")); err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	WriteJSON(w, ok)
}

// recoverResults waits for the scan to end, then lists its files of ?type=.
func (s *server) recoverResults(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	typ := q.Get("type")
	if typ == "" {
		typ = "all"
	}
	res, err := s.Recover.Results(r.Context(), r.PathValue("id"), typ, q.Get("showExisting") == "1")
	if err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	WriteJSON(w, res)
}

func (s *server) recoverRaw(w http.ResponseWriter, r *http.Request) {
	f, it, err := s.Recover.Open(r.PathValue("scanId"), r.PathValue("id"))
	serveOpened(w, r, f, it.Name, err)
}

// statusReason is the tooltip text for each status emblem.
var statusReason = map[string]string{
	recovery.Identical: "Byte-identical: its SHA-256 matches the file that was deleted.",
	recovery.Damaged:   "Damaged: the file was deleted, but some of its blocks were reused by newer files, so the content differs.",
	recovery.Unknown:   "Unknown: there is no record of this file being deleted here, so the content cannot be checked.",
}

func (s *server) recoverInfo(w http.ResponseWriter, r *http.Request) {
	it, err := s.Recover.Item(r.PathValue("scanId"), r.PathValue("id"))
	if err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	WriteJSON(w, struct {
		recovery.Item
		Mime   string `json:"mime"`
		Reason string `json:"reason"`
		Note   string `json:"note"`
	}{it, mimeOf(it.Name, false), statusReason[it.Status],
		"Deleted files with identical content are shown once."})
}

func (s *server) recoverRestore(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ScanID string   `json:"scanId"`
		IDs    []string `json:"ids"`
		To     string   `json:"to"`
	}
	if err := Decode(w, r, &req); err != nil {
		WriteErr(w, r, err, nil)
		return
	}
	if req.To == "" {
		req.To = "original"
	}
	paths, err := s.Recover.Restore(req.ScanID, req.IDs, req.To)
	if err != nil {
		WriteErr(w, r, err, map[string]any{"paths": paths})
		return
	}
	WriteJSON(w, map[string]any{"paths": paths})
}

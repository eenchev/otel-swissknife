package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/capture"
)

// streamTick is how often a stream sends new rows; streamPing is the
// longest time without a message, so proxies keep the connection.
const (
	streamTick    = time.Second
	streamPing    = 15 * time.Second
	streamTimeout = 10 * time.Second // to write one message
	maxStreams    = 16
	// maxPending is the most rows that a stream follows for a later
	// backend answer.
	maxPending = 2000
)

// streams counts the open item streams and ends them when the server
// shuts down.
type streams struct {
	mu   sync.Mutex
	open int
	done chan struct{}
}

func (st *streams) enter() (<-chan struct{}, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.done == nil {
		st.done = make(chan struct{})
	}
	if st.open >= maxStreams {
		return nil, false
	}
	st.open++
	return st.done, true
}

func (st *streams) leave() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.open--
}

// CloseStreams ends the open item streams (for http.Server.RegisterOnShutdown).
func (s *Server) CloseStreams() {
	st := &s.streams
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.done == nil {
		st.done = make(chan struct{})
	}
	select {
	case <-st.done:
	default:
		close(st.done)
	}
}

// streamRaw adds the item stream route.
func (s *Server) streamRaw(raw func(rawRoute, http.HandlerFunc)) {
	raw(rawRoute{
		"GET /api/v1/captures/{id}/stream",
		"Follow the captured items live as server-sent events of rows (see docs/item-feed.md)",
		"text/event-stream", []string{"limit", "q", "trace_id", "service", "name", "status", "errors", "from"},
	}, s.stream)
}

// streamMsg is one event of the item stream.
type streamMsg struct {
	// Reset is set when Items replace the list (the first message, and
	// the first after the feed was too fast); otherwise Items are new.
	Reset bool          `json:"reset"`
	Items []capture.Row `json:"items"`
	// Skipped is set when more new items came than one message holds.
	Skipped bool `json:"skipped,omitempty"`
	// NextBefore pages to older items (GET .../rows?before=), with Reset.
	NextBefore uint64 `json:"next_before,omitempty"`
	// Updates are new backend answers of rows sent before.
	Updates []statusUpdate `json:"updates,omitempty"`
	Total   int            `json:"total"`
	// Fast is set while the feed is above the rate limit: then the
	// stream sends no rows.
	Fast bool `json:"fast"`
	capture.Feed
}

type statusUpdate struct {
	Seq    uint64 `json:"seq"`
	Status string `json:"status"`
}

// feedState is what a stream has sent so far.
type feedState struct {
	last    uint64            // newest seq sent
	pending map[uint64]string // rows sent while waiting for the backend
	order   []uint64          // the pending seqs, oldest first
	sent    []byte            // the last message, to skip one that did not change
	fast    bool
	first   bool
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	sess, err := s.session(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	q, err := itemQuery(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	q.Before, q.After, q.To = 0, 0, time.Time{}
	q.Limit = min(max(q.Limit, 1), maxLimit)
	done, ok := s.streams.enter()
	if !ok {
		writeErr(w, httpError{http.StatusServiceUnavailable, "too many open item streams: use GET .../rows"})
		return
	}
	defer s.streams.leave()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	st := &feedState{pending: map[uint64]string{}, first: true}
	tick := time.NewTicker(streamTick)
	defer tick.Stop()
	lastWrite := time.Time{}
	for {
		msg := s.nextMsg(sess, q, st)
		b, _ := json.Marshal(msg)
		var frame []byte
		switch {
		case !bytes.Equal(b, st.sent):
			st.sent = b
			frame = append(append([]byte("event: rows\ndata: "), b...), "\n\n"...)
		case time.Since(lastWrite) >= streamPing:
			frame = []byte(": ping\n\n")
		}
		if frame != nil {
			_ = rc.SetWriteDeadline(time.Now().Add(streamTimeout))
			if _, err := w.Write(frame); err != nil || rc.Flush() != nil {
				return
			}
			lastWrite = time.Now()
		}
		select {
		case <-r.Context().Done():
			return
		case <-done:
			return
		case <-tick.C:
		}
	}
}

// nextMsg is the next message of a stream: the new rows (none while the
// feed is too fast) and the new answers of pending rows.
func (s *Server) nextMsg(sess *capture.Session, q capture.Query, st *feedState) streamMsg {
	rate := sess.Rate(q)
	info := sess.Info()
	msg := streamMsg{Items: []capture.Row{}, Total: info.Buffered, Fast: s.fast(rate)}
	msg.Feed = s.feed(rate, q, info)
	msg.Updates = st.updates(sess)
	if msg.Fast {
		st.fast = true
		return msg
	}
	if st.first || st.fast {
		msg.Reset, st.last, st.first, st.fast = true, 0, false, false
		st.pending, st.order = map[uint64]string{}, nil
		msg.Updates = nil
	}
	pq := q
	pq.After = st.last
	page := sess.Find(pq)
	msg.Skipped = page.NextBefore != 0 && !msg.Reset
	if msg.Reset {
		msg.NextBefore = page.NextBefore
	}
	for i, rec := range page.Items {
		row := rec.Row()
		if i == 0 {
			st.last = row.Seq
		}
		msg.Items = append(msg.Items, row)
		if row.Status == "pending" {
			st.follow(row.Seq)
		}
	}
	return msg
}

// follow keeps a pending row, to send its backend answer later.
func (st *feedState) follow(seq uint64) {
	st.pending[seq] = "pending"
	st.order = append(st.order, seq)
	if len(st.order) > maxPending {
		delete(st.pending, st.order[0])
		st.order = st.order[1:]
	}
}

// updates are the new statuses of the pending rows. A row that has its
// answer, or that left the buffer, is not followed any more.
func (st *feedState) updates(sess *capture.Session) []statusUpdate {
	var out []statusUpdate
	keep := st.order[:0]
	for _, seq := range st.order {
		rec := sess.Get(seq)
		if rec == nil {
			delete(st.pending, seq)
			continue
		}
		if now := rec.Status(); now != st.pending[seq] {
			out = append(out, statusUpdate{seq, now})
			st.pending[seq] = now
		}
		if st.pending[seq] == "pending" {
			keep = append(keep, seq)
		} else {
			delete(st.pending, seq)
		}
	}
	st.order = keep
	return out
}

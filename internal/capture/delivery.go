package capture

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// In the distributed roles, an analyzer captures the items and the
// ingestor knows the answers of the destinations. The ingestor sends them
// to the analyzer (flow.Delivery), often before the item is saved. When the
// item is in the store already, the analyzer saves the answer as an update:
// one more line in the segments of the capture. Main puts the updates on
// the items (docs/ingest.md#delivery-results).
//
// The standalone role knows the answers itself, but an answer can come after
// the save of the item too. The next save then writes the update.

// maxWaiting is the most events with captured items that wait for their
// delivery. The deliveries of the events over it are lost.
const maxWaiting = 50000

// UnknownAfter is how long an item waits for its delivery on Main, before
// its state is unknown: the ingestor stopped, or it dropped the result.
const UnknownAfter = 5 * time.Minute

// unknown stands for a delivery that did not arrive.
var unknown = &flow.Delivery{}

// DeliveryStats count the deliveries that this process got.
type DeliveryStats struct {
	// Joined found their captured items. Orphans are of events that this
	// process did not see; they are saved for the process that captured
	// them. Lost are the events over maxWaiting.
	Joined, Orphans, Lost atomic.Uint64
}

// deliveries are the events whose items wait for their delivery.
type deliveries struct {
	mu      sync.Mutex
	waiting map[string]*awaited
	// order is the ids of waiting, the oldest first; the ids that have
	// their delivery stay in it until they are the oldest.
	order []string
	// encoding stops a delivery while a save encodes the items: an item
	// is either saved with the answer, or it gets an update.
	encoding sync.Mutex
	stats    DeliveryStats
}

// awaited is an event with captured items, in each of its sessions.
type awaited struct {
	req   *flow.Request
	items []*awaitedItems
}

// awaitedItems are the items of an event in one session. An event can have
// more items than the buffer: the first ones can leave it before a save,
// thus saved keeps what a save did with the items before last.
type awaitedItems struct {
	s     *Session
	last  *Record
	saved bool
}

// add notes one more item of the event.
func (a *awaitedItems) add(r *Record) {
	a.saved = a.wasSaved()
	a.last = r
}

// wasSaved reports whether a save encoded an item without the answer.
func (a *awaitedItems) wasSaved() bool {
	return a.saved || (a.last != nil && atomic.LoadInt32(&a.last.size) != 0)
}

// update is a stored delivery. The key delivery comes first in its JSON:
// isUpdate tells it from an item.
type update struct {
	Delivery *flow.Delivery `json:"delivery"`
	Seq      uint64         `json:"seq"`
	Captured time.Time      `json:"captured"`
	// orphan is set when this process does not have the items.
	orphan bool
}

var updatePrefix = []byte(`{"delivery":`)

func isUpdate(data json.RawMessage) bool { return bytes.HasPrefix(data, updatePrefix) }

// wait notes that r, just stored in s, waits for the delivery of its event.
func (d *deliveries) wait(s *Session, r *Record, req *flow.Request) {
	if req == nil || req.Source == nil || !req.Awaiting() {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	id := req.Source.EventID
	a := d.waiting[id]
	if a == nil {
		if d.waiting == nil {
			d.waiting = map[string]*awaited{}
		}
		a = &awaited{req: req}
		d.waiting[id] = a
		d.order = append(d.order, id)
		for len(d.order) > maxWaiting {
			if _, ok := d.waiting[d.order[0]]; ok {
				delete(d.waiting, d.order[0])
				d.stats.Lost.Add(1)
			}
			d.order = d.order[1:]
		}
	}
	if s.tail {
		return // never saved
	}
	i := slices.IndexFunc(a.items, func(x *awaitedItems) bool { return x.s == s })
	if i < 0 {
		i = len(a.items)
		a.items = append(a.items, &awaitedItems{s: s})
	}
	a.items[i].add(r)
}

// take returns the event that waits for dl, or nil. The event stops to
// wait, unless more deliveries of it come.
func (d *deliveries) take(dl *flow.Delivery) *awaited {
	d.mu.Lock()
	defer d.mu.Unlock()
	a := d.waiting[dl.EventID]
	if a != nil && !dl.More {
		delete(d.waiting, dl.EventID)
	}
	return a
}

// DeliveryStats returns the counters of Deliver, and how many events with
// captured items wait for their delivery.
func (m *Manager) DeliveryStats() (st *DeliveryStats, waiting int) {
	m.deliveries.mu.Lock()
	defer m.deliveries.mu.Unlock()
	return &m.deliveries.stats, len(m.deliveries.waiting)
}

// Deliver puts the answers of the destinations on the captured items. seen
// tells whether this process handled an event: a delivery of a seen event
// without items here is of an event that no capture kept.
func (m *Manager) Deliver(ds []flow.Delivery, seen func(eventID string) bool) {
	d := &m.deliveries
	d.encoding.Lock()
	defer d.encoding.Unlock()
	for i := range ds {
		dl := &ds[i]
		a := d.take(dl)
		switch {
		case a != nil:
			d.stats.Joined.Add(1)
			a.req.Deliver(dl)
			for _, x := range a.items {
				if x.wasSaved() {
					x.s.addUpdate(&update{Delivery: dl, Seq: m.seq.Add(1), Captured: time.Now()})
				}
			}
		case !seen(dl.EventID):
			d.stats.Orphans.Add(1)
			u := &update{Delivery: dl, Seq: m.seq.Add(1), Captured: time.Now(), orphan: true}
			for _, s := range (*m.bySignal.Load())[dl.Signal] {
				if !s.tail {
					s.addUpdate(u)
				}
			}
		}
	}
}

// addUpdate keeps an update for the next saves; at most one for each item
// that the buffer can hold.
func (s *Session) addUpdate(u *update) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updates = append(s.updates, u)
	if n := len(s.updates) - len(s.ring); n > 0 {
		s.updates = slices.Clone(s.updates[n:])
	}
}

// answered adds an update for each request that had no final answer at the
// last save and has it now, and notes the requests without one. Only for
// the requests that this process forwards: the others get a Delivery.
func (s *Session) answered(seq *atomic.Uint64) {
	var open []*flow.Request
	for _, r := range s.records() {
		q := r.Request
		if q == nil || q.Source != nil || (len(open) > 0 && open[len(open)-1] == q) {
			continue
		}
		if q.Pending() {
			open = append(open, q)
		}
	}
	for _, q := range s.unanswered {
		if q.Pending() {
			continue
		}
		v := q.View()
		d := &flow.Delivery{
			EventID: requestKey(v.ID, v.Received), Signal: v.Signal, Forwarded: v.Forwarded, Results: v.Results,
		}
		s.addUpdate(&update{Delivery: d, Seq: seq.Add(1), Captured: time.Now()})
	}
	s.unanswered = open
}

// updateItems encodes the updates for the store, newest first. It drops
// those whose items left the buffer: an update is newer than its items,
// thus older than oldest (the first seq in the buffer) means gone. The
// items of an orphan are in the partition of another process: when a full
// buffer has only newer items, Main does not show them. An orphan that
// stays longer would also keep all the segments after it in the store.
func (s *Session) updateItems(oldest uint64, cutoff time.Time) []storage.Item {
	s.mu.Lock()
	var full time.Time // the capture time of the oldest item in a full buffer
	if s.size > 0 && s.size == len(s.ring) {
		full = s.at(s.size - 1).Captured
	}
	s.updates = slices.DeleteFunc(s.updates, func(u *update) bool {
		if u.orphan {
			return u.Captured.Before(cutoff) || u.Captured.Before(full)
		}
		return u.Captured.Before(cutoff) || u.Seq < oldest
	})
	us := slices.Clone(s.updates)
	s.mu.Unlock()
	out := make([]storage.Item, 0, len(us))
	for _, u := range slices.Backward(us) {
		b, err := json.Marshal(u)
		if err != nil {
			slog.Warn("skipping a delivery that does not encode", "event_id", u.Delivery.EventID, "err", err)
			continue
		}
		out = append(out, storage.Item{Seq: u.Seq, Time: u.Captured, Data: b})
	}
	return out
}

// partUpdates adds the updates of a stored partition to us. The updates that
// an earlier refresh got come without data.
func (s *Session) partUpdates(c storage.Capture, us map[storedKey]*update) {
	for _, it := range c.Items {
		k := storedKey{c.Origin.Part, it.Seq}
		if u := s.storedUpdates[k]; u != nil {
			us[k] = u
			continue
		}
		if !isUpdate(it.Data) {
			continue
		}
		u := &update{}
		if err := json.Unmarshal(it.Data, u); err != nil || u.Delivery == nil {
			slog.Warn("skipping a stored delivery", "capture", c.ID, "err", err)
			continue
		}
		us[k] = u
	}
}

// applyUpdates puts the updates on the loaded records of their events. The
// newest update of an event wins. A record that waits too long becomes
// unknown. A record without an event is from a process that forwarded the
// request itself, and that stopped: nothing more comes.
func applyUpdates(recs []*Record, us map[storedKey]*update, now time.Time) {
	byEvent := make(map[string]*update, len(us))
	for _, u := range us {
		if o := byEvent[u.Delivery.EventID]; o == nil || o.Captured.Before(u.Captured) {
			byEvent[u.Delivery.EventID] = u
		}
	}
	for _, r := range recs {
		if r.loaded == nil || (r.EventID == "" && !r.loaded.pending) {
			continue
		}
		id, wait := r.EventID, UnknownAfter
		if id == "" {
			id, wait = r.RequestKey(), 0
		}
		if u := byEvent[id]; u != nil {
			r.loaded.delivery.Store(u.Delivery)
		} else if r.loaded.pending && r.loaded.delivery.Load() == nil && now.Sub(r.Captured) > wait {
			r.loaded.delivery.Store(unknown)
		}
	}
}

// RequestView is the request that the item came in, with the answers of the
// destinations; ok is false for an item without one. The item can be from
// this process or from the store.
func (r *Record) RequestView() (v flow.RequestView, ok bool) {
	if r.Request != nil {
		return r.Request.View(), true
	}
	switch req := r.loadedRequest().(type) {
	case flow.RequestView:
		return req, true
	case json.RawMessage:
		return v, json.Unmarshal(req, &v) == nil
	}
	return v, false
}

// answer is what the destinations answered to the request of a stored
// record; nil when the record does not have it.
func (r *Record) answer() *flow.Delivery {
	if r.loaded == nil {
		return nil
	}
	if d := r.loaded.delivery.Load(); d != nil {
		if d == unknown {
			return nil
		}
		return d
	}
	var v flow.RequestView
	if r.loaded.pending || json.Unmarshal(r.requestJSON(), &v) != nil {
		return nil
	}
	return &flow.Delivery{EventID: r.EventID, Signal: r.Signal, Forwarded: v.Forwarded, Results: v.Results}
}

// loadedRequest is the stored request with the delivery that came later.
func (r *Record) loadedRequest() any {
	raw := r.requestJSON()
	if len(raw) == 0 {
		return nil
	}
	d := r.loaded.delivery.Load()
	if d == nil {
		return raw
	}
	var v flow.RequestView
	if err := json.Unmarshal(raw, &v); err != nil {
		return raw
	}
	if v.Status = r.Status(); d != unknown {
		v.Forwarded, v.Results = d.Forwarded, d.Results
	}
	return v
}

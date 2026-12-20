package capture

import (
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eenchev/otel-swissknife/internal/storage"
)

// persister saves the captures with persist: true to a store and applies
// the retention caps. It reads sessions only through Info and records, so
// it does not depend on how a session keeps its items.
type persister struct {
	mu    sync.RWMutex
	store storage.Store
	// saved is what the store has for each capture, to skip saves that
	// change nothing.
	saved map[string]savedState
	// retention caps the stored items; zero values mean no cap.
	maxAge   time.Duration
	maxBytes int64
	// savesOK and savesFailed count the store saves of single captures.
	savesOK, savesFailed atomic.Uint64
}

func (p *persister) retention() (maxAge time.Duration, maxBytes int64) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.maxAge, p.maxBytes
}

func (p *persister) getStore() storage.Store {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.store
}

// forget removes a deleted capture from the store.
func (p *persister) forget(id string) {
	p.mu.Lock()
	delete(p.saved, id)
	store := p.store
	p.mu.Unlock()
	if store != nil {
		if err := store.Delete(id); err != nil {
			slog.Warn("removing a stored capture", "capture", id, "err", err)
		}
	}
}

// SetStore sets where captures with persist: true are kept (nil: not
// kept). Call it before Load.
func (m *Manager) SetStore(st storage.Store) {
	m.persist.mu.Lock()
	defer m.persist.mu.Unlock()
	m.persist.store, m.persist.saved = st, map[string]savedState{}
}

// Store returns the store, or nil.
func (m *Manager) Store() storage.Store { return m.persist.getStore() }

// SetRetention caps the persisted items: items older than maxAge, and
// the oldest items past maxBytes in all files, are not saved. Zero means
// no cap.
func (m *Manager) SetRetention(maxAge time.Duration, maxBytes int64) {
	m.persist.mu.Lock()
	defer m.persist.mu.Unlock()
	m.persist.maxAge, m.persist.maxBytes = maxAge, maxBytes
}

// SaveCounts returns the saves of single captures to the store that
// worked and that failed. A capture that did not change is not saved.
func (m *Manager) SaveCounts() (ok, failed uint64) {
	return m.persist.savesOK.Load(), m.persist.savesFailed.Load()
}

// savedSession is the metadata of a stored capture. The JSON key of the
// definition stays "spec", so older stores load.
type savedSession struct {
	Spec    Definition `json:"spec"`
	Created time.Time  `json:"created"`
	Matched uint64     `json:"matched"`
	Stored  uint64     `json:"stored"`
	Skipped uint64     `json:"skipped"`
	// Imported is set for a capture made from a bundle.
	Imported *Imported `json:"imported,omitempty"`
}

// savedState is what a save wrote: when it is the same, the save is
// skipped.
type savedState struct {
	meta   string
	items  int
	newest uint64
}

func stateOf(c storage.Capture) savedState {
	st := savedState{meta: string(c.Meta), items: len(c.Items)}
	if len(c.Items) > 0 {
		st.newest = c.Items[0].Seq
	}
	return st
}

// Save writes every capture with persist: true to the store, within the
// retention caps. Captures that did not change are not written again.
func (m *Manager) Save() error {
	var list []*Session
	for _, s := range m.all() {
		if !s.tail && s.def().Persist {
			list = append(list, s)
		}
	}
	return m.persist.save(list)
}

func (p *persister) save(list []*Session) error {
	store := p.getStore()
	if store == nil {
		return nil
	}
	maxAge, maxBytes := p.retention()
	caps := make([]storage.Capture, 0, len(list))
	for _, s := range list {
		c, err := encodeSession(s, maxAge)
		if err != nil {
			return err
		}
		caps = append(caps, c)
	}
	capSize(caps, maxBytes)
	var errs []error
	for _, c := range caps {
		st := stateOf(c)
		p.mu.RLock()
		same := p.saved[c.ID] == st
		p.mu.RUnlock()
		if same {
			continue
		}
		if err := store.Save(c); err != nil {
			p.savesFailed.Add(1)
			errs = append(errs, err)
			continue
		}
		p.savesOK.Add(1)
		p.mu.Lock()
		p.saved[c.ID] = st
		p.mu.Unlock()
	}
	return errors.Join(errs...)
}

// encodeSession encodes the records not older than maxAge (0: all).
func encodeSession(s *Session, maxAge time.Duration) (storage.Capture, error) {
	info := s.Info()
	meta, err := json.Marshal(savedSession{
		Spec: info.Definition, Created: info.Created, Matched: info.Matched, Stored: info.Stored, Skipped: info.Skipped,
		Imported: info.Imported,
	})
	if err != nil {
		return storage.Capture{}, err
	}
	c := storage.Capture{ID: info.ID, Meta: meta}
	cutoff := time.Time{}
	if maxAge > 0 && info.Imported == nil {
		cutoff = time.Now().Add(-maxAge)
	}
	for _, r := range s.records() {
		if r.Captured.Before(cutoff) {
			break // newest first: the rest are older
		}
		b, err := json.Marshal(r.saved())
		if err != nil {
			slog.Warn("skipping a capture item that does not encode", "capture", info.ID, "err", err)
			continue
		}
		c.Items = append(c.Items, storage.Item{Seq: r.Seq, Time: r.Captured, Data: b})
	}
	return c, nil
}

// capSize removes the oldest items of all captures until the total size
// (with the metadata) is at most maxBytes (0: no cap).
func capSize(caps []storage.Capture, maxBytes int64) {
	if maxBytes <= 0 {
		return
	}
	type ref struct{ c, i int }
	var total int64
	var all []ref
	for c := range caps {
		total += int64(len(caps[c].Meta)) + 16 // with the "records" key
		for i := range caps[c].Items {
			total += int64(len(caps[c].Items[i].Data)) + 1
			all = append(all, ref{c, i})
		}
	}
	if total <= maxBytes {
		return
	}
	if meta := total - itemBytes(caps); meta > maxBytes {
		// The metadata stays: a capture definition is never removed to
		// meet the cap. The captures then keep no items.
		slog.Warn("the metadata of the persisted captures alone is over storage.raw.max_size: "+
			"no items are saved", "metadata_bytes", meta, "max_size", maxBytes)
	}
	sort.Slice(all, func(a, b int) bool {
		return caps[all[a].c].Items[all[a].i].Time.Before(caps[all[b].c].Items[all[b].i].Time)
	})
	keep := make([]int, len(caps)) // the number of items each capture keeps
	for c := range caps {
		keep[c] = len(caps[c].Items)
	}
	for _, r := range all {
		if total <= maxBytes {
			break
		}
		total -= int64(len(caps[r.c].Items[r.i].Data)) + 1
		keep[r.c]--
	}
	for c := range caps {
		caps[c].Items = caps[c].Items[:keep[c]] // newest first: the oldest go
	}
}

// itemBytes is the size of the items of caps, as capSize counts it.
func itemBytes(caps []storage.Capture) int64 {
	var n int64
	for _, c := range caps {
		for _, it := range c.Items {
			n += int64(len(it.Data)) + 1
		}
	}
	return n
}

// Expire drops the items older than the retention age from all captures
// and live tails, except imported captures. It returns the number of
// items dropped.
func (m *Manager) Expire(now time.Time) int {
	maxAge, _ := m.persist.retention()
	if maxAge <= 0 {
		return 0
	}
	n := 0
	for _, s := range m.all() {
		n += s.expire(now.Add(-maxAge))
	}
	return n
}

// RawHorizon is the capture time of the oldest raw item that the
// retention keeps; zero when there is no age cap.
func (m *Manager) RawHorizon(now time.Time) time.Time {
	maxAge, _ := m.persist.retention()
	if maxAge <= 0 {
		return time.Time{}
	}
	return now.Add(-maxAge)
}

// Load restores stored captures. Captures that already exist (e.g. from
// config) keep their definition but get the stored items.
func (m *Manager) Load() error {
	st := m.Store()
	if st == nil {
		return nil
	}
	caps, err := st.Load()
	// A capture over the read cap is skipped, not a reason to stop.
	if err != nil && len(caps) == 0 && !errors.Is(err, storage.ErrTooLarge) {
		return err
	}
	if err != nil {
		slog.Warn("skipping unreadable stored captures", "err", err)
	}
	for _, c := range caps {
		m.restore(c)
	}
	return nil
}

func (m *Manager) restore(c storage.Capture) {
	var saved savedSession
	if err := json.Unmarshal(c.Meta, &saved); err != nil {
		slog.Warn("skipping a stored capture", "capture", c.ID, "err", err)
		return
	}
	s, err := m.Session(saved.Spec.ID)
	if err != nil {
		if _, err := m.Create(saved.Spec); err != nil {
			slog.Warn("skipping a stored capture", "capture", c.ID, "err", err)
			return
		}
		s, _ = m.Session(saved.Spec.ID)
	}
	items := c.Items
	if saved.Imported == nil {
		items = m.unexpired(items)
	}
	recs := make([]*Record, 0, len(items))
	for _, it := range items {
		r := &Record{}
		if err := json.Unmarshal(it.Data, r); err != nil {
			slog.Warn("skipping a stored capture item", "capture", c.ID, "err", err)
			continue
		}
		recs = append(recs, r)
		m.observeSeq(r.Seq)
	}
	counts := Counts{Created: saved.Created, Matched: saved.Matched, Stored: saved.Stored, Skipped: saved.Skipped}
	s.restore(recs, counts, saved.Imported)
}

// unexpired returns the items (newest first) not older than the
// retention age.
func (m *Manager) unexpired(items []storage.Item) []storage.Item {
	maxAge, _ := m.persist.retention()
	if maxAge <= 0 {
		return items
	}
	cutoff := time.Now().Add(-maxAge)
	for i, it := range items {
		if it.Time.Before(cutoff) {
			return items[:i]
		}
	}
	return items
}

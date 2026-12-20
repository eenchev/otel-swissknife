package capture

import (
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"time"

	"github.com/eenchev/otel-swissknife/internal/storage"
)

// SetStore sets where captures with persist: true are kept (nil: not
// kept). Call it before Load.
func (m *Manager) SetStore(st storage.Store) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.store, m.saved = st, map[string]savedState{}
}

// Store returns the store, or nil.
func (m *Manager) Store() storage.Store {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.store
}

// SaveCounts returns the saves of single captures to the store that
// worked and that failed. A capture that did not change is not saved.
func (m *Manager) SaveCounts() (ok, failed uint64) { return m.savesOK.Load(), m.savesFailed.Load() }

// savedSession is the metadata of a stored capture.
type savedSession struct {
	Spec    Spec      `json:"spec"`
	Created time.Time `json:"created"`
	Matched uint64    `json:"matched"`
	Stored  uint64    `json:"stored"`
	Skipped uint64    `json:"skipped"`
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
	m.mu.RLock()
	store := m.store
	var list []*Session
	for _, id := range m.order {
		if s := m.sessions[id]; s.spec.Persist {
			list = append(list, s)
		}
	}
	maxAge, maxBytes := m.maxAge, m.maxBytes
	m.mu.RUnlock()
	if store == nil {
		return nil
	}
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
		m.mu.RLock()
		same := m.saved[c.ID] == st
		m.mu.RUnlock()
		if same {
			continue
		}
		if err := store.Save(c); err != nil {
			m.savesFailed.Add(1)
			errs = append(errs, err)
			continue
		}
		m.savesOK.Add(1)
		m.mu.Lock()
		m.saved[c.ID] = st
		m.mu.Unlock()
	}
	return errors.Join(errs...)
}

// encodeSession encodes the records not older than maxAge (0: all).
func encodeSession(s *Session, maxAge time.Duration) (storage.Capture, error) {
	info := s.Info()
	meta, err := json.Marshal(savedSession{
		Spec: info.Spec, Created: info.Created, Matched: info.Matched, Stored: info.Stored, Skipped: info.Skipped,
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
	m.mu.RLock()
	maxAge := m.maxAge
	list := make([]*Session, 0, len(m.sessions)+len(m.tails))
	for _, s := range m.sessions {
		list = append(list, s)
	}
	for _, s := range m.tails {
		list = append(list, s)
	}
	m.mu.RUnlock()
	if maxAge <= 0 {
		return 0
	}
	n := 0
	for _, s := range list {
		n += s.expire(now.Add(-maxAge))
	}
	return n
}

// RawHorizon is the capture time of the oldest raw item that the
// retention keeps; zero when there is no age cap.
func (m *Manager) RawHorizon(now time.Time) time.Time {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.maxAge <= 0 {
		return time.Time{}
	}
	return now.Add(-m.maxAge)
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
	recs := make([]*Record, 0, len(c.Items))
	for _, it := range items {
		r := &Record{}
		if err := json.Unmarshal(it.Data, r); err != nil {
			slog.Warn("skipping a stored capture item", "capture", c.ID, "err", err)
			continue
		}
		recs = append(recs, r)
		for {
			cur := seq.Load()
			if r.Seq <= cur || seq.CompareAndSwap(cur, r.Seq) {
				break
			}
		}
	}
	s.load(recs)
	s.mu.Lock()
	s.matched, s.stored, s.skipped, s.created = saved.Matched, saved.Stored, saved.Skipped, saved.Created
	s.imported = saved.Imported
	s.mu.Unlock()
}

// unexpired returns the items (newest first) not older than the
// retention age.
func (m *Manager) unexpired(items []storage.Item) []storage.Item {
	m.mu.RLock()
	maxAge := m.maxAge
	m.mu.RUnlock()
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

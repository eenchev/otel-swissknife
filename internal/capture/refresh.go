package capture

import (
	"cmp"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/eenchev/otel-swissknife/internal/storage"
)

// Refresh loads the stored partitions of the captures that m has, for
// Main: the analyzers write the items, Main shows all of them. Each
// refresh replaces the items in one step, so a reader never sees half of
// them. A stored capture that the catalog does not have stays out. An
// imported capture keeps the items of its bundle; after the user resumes
// it, it also gets the new items of the analyzers.
func (m *Manager) Refresh() error {
	st := m.Store()
	if st == nil {
		return nil
	}
	m.refreshing.Lock()
	defer m.refreshing.Unlock()
	caps, err := m.loadNew(st)
	if errors.Is(err, storage.ErrUnchanged) {
		return nil // the sessions have all items
	}
	if err != nil && len(caps) == 0 {
		return err
	}
	if err != nil {
		slog.Warn("skipping unreadable stored captures", "err", err)
	}
	stored := map[string][]storage.Capture{}
	for _, parts := range byCapture(caps) {
		stored[parts[0].ID] = parts
	}
	for _, d := range m.Definitions() {
		s, serr := m.Session(d.ID)
		if serr != nil || s.importOnly() {
			continue
		}
		if mg, ok := merge(stored[d.ID]); ok {
			mg.partial = err != nil
			m.refresh(s, mg)
		} else if err == nil && s.Info().Imported == nil {
			s.clear() // the store has nothing more, for example after the retention
		}
	}
	return nil
}

// newLoader is a store that gives the data of an item only once.
type newLoader interface {
	LoadNew() ([]storage.Capture, error)
	Forget(id string)
}

// loadNew loads the stored captures. The items that an earlier refresh got
// can come without data: a session has them, or left them out for good (too
// old, or over its limit). A session that is new or whose definition changed
// needs the data of all its items again.
func (m *Manager) loadNew(st storage.Store) ([]storage.Capture, error) {
	nl, ok := st.(newLoader)
	if !ok {
		return st.Load()
	}
	seen := map[string]viewed{}
	for _, s := range m.all() {
		d := s.def()
		v := viewed{s, d.Version, d.Cleared}
		if m.viewed[d.ID] != v {
			nl.Forget(d.ID)
		}
		seen[d.ID] = v
	}
	m.viewed = seen
	return nl.LoadNew()
}

// viewed is the state of a session at a refresh.
type viewed struct {
	s       *Session
	version uint64
	cleared time.Time
}

// refresh gives s the records of all partitions. Each analyzer counts its
// records on its own, so two records can have the same seq. A new record
// gets a seq of Main: its capture time in microseconds, or the next number
// when that is taken or in the past. Thus the numbers go up in the order
// in which Main got the records, a record keeps its number, and most
// numbers are the same after a restart of Main.
func (m *Manager) refresh(s *Session, mg merged) {
	have := map[storedKey]*Record{}
	for _, r := range s.records() {
		have[r.key()] = r
	}
	known := have
	if s.tail {
		known = nil // the items of a tail change (keepSeen)
	}
	recs, us, _ := m.collect(s, mg, known)
	if s.tail {
		recs = keepSeen(recs, have, time.Now())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.storedUpdates = us
	sv := mg.saved
	c := Counts{Created: sv.Created, Matched: sv.Matched, Stored: sv.Stored, Skipped: sv.Skipped}
	if b := s.bundle; b != nil {
		c = Counts{b.Created, b.Matched + c.Matched, b.Stored + c.Stored, b.Skipped + c.Skipped}
		recs = append(recs, s.bundledLocked(m.origin)...)
	}
	sortNewest(recs)
	recs = recs[:min(len(recs), len(s.ring))] // the newest
	for _, r := range slices.Backward(recs) {
		if r.stored == 0 && r.origin != m.origin {
			s.viewSeq = max(s.viewSeq+1, uint64(max(r.Captured.UnixMicro(), 1)))
			r.stored, r.Seq = r.Seq, s.viewSeq
		}
	}
	slices.SortFunc(recs, func(a, b *Record) int { return cmp.Compare(b.Seq, a.Seq) })
	if at := s.def().Cleared; !at.IsZero() { // a clear during the load
		recs = slices.DeleteFunc(recs, func(r *Record) bool { return r.Captured.Before(at) })
	}
	s.clearLocked()
	s.restoreLocked(recs, c, s.imported)
}

// bundledLocked are the records that came with the bundle of an imported
// capture: only this process (self) has them. Call with s.mu held.
func (s *Session) bundledLocked(self *storage.Identity) []*Record {
	return slices.DeleteFunc(s.recordsLocked(), func(r *Record) bool { return r.origin != self })
}

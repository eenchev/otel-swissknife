package capture

import (
	"cmp"
	"errors"
	"log/slog"
	"slices"
	"sort"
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
	for {
		again, err := m.refreshOnce(st)
		if err != nil || !again {
			return err
		}
	}
}

// refreshOnce is one try of Refresh. again is true when a session needs more
// of the stored items than the try loaded: the next try loads them.
func (m *Manager) refreshOnce(st storage.Store) (again bool, _ error) {
	caps, err := m.loadNew(st)
	if errors.Is(err, storage.ErrUnchanged) {
		return false, nil // the sessions have all items
	}
	if err != nil && len(caps) == 0 {
		return false, err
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
			mg.cut(m.want(d))
			if !m.refresh(s, mg) {
				again = true
			}
		} else if err == nil && s.Info().Imported == nil {
			s.clear() // the store has nothing more, for example after the retention
		}
	}
	return again, nil
}

// newLoader is a store that gives the data of an item only once.
type newLoader interface {
	LoadNew(want map[string]int) ([]storage.Capture, error)
	Forget(id string)
}

// loadNew loads the stored captures. The items that an earlier refresh got
// can come without data: a session has them, or left them out for good (too
// old, or over its limit). A session that is new or whose definition changed
// needs the data of all its items again.
//
// limits.max_items is the limit of the cluster: each analyzer stores up to
// that many items, and Main loads only the newest of all of them. Thus its
// work does not grow with the count of the analyzers.
func (m *Manager) loadNew(st storage.Store) ([]storage.Capture, error) {
	nl, ok := st.(newLoader)
	if !ok {
		return st.Load()
	}
	seen, want := map[string]viewed{}, map[string]int{}
	for _, s := range m.all() {
		if s.tail {
			continue // not in this store
		}
		d := s.def()
		v := viewed{s, d.Version, d.Cleared}
		if m.viewed[d.ID] != v {
			delete(m.reach, d.ID)
			m.whole[d.ID] = true
		}
		if m.whole[d.ID] {
			nl.Forget(d.ID)
		}
		seen[d.ID] = v
		want[d.ID] = m.want(*d)
	}
	m.viewed = seen
	return nl.LoadNew(want)
}

// want is how many stored items a refresh loads of the capture d, 0 for all.
func (m *Manager) want(d Definition) int {
	if d.Limits.StopWhenFull {
		return 0 // it keeps the oldest items
	}
	return d.Limits.MaxItems * max(m.reach[d.ID], 1)
}

// cut leaves about want of the newest items (0: all) in mg, never less. The
// segments that the store loads also have older ones, which the session does
// not need: they are not decoded.
func (mg merged) cut(want int) {
	total := 0
	var from, to int64
	for i, p := range mg.parts {
		if n := len(p.c.Items); n > 0 {
			newest, oldest := p.c.Items[0].Time.UnixNano(), p.c.Items[n-1].Time.UnixNano()
			if total == 0 {
				from, to = oldest, newest
			}
			from, to = min(from, oldest), max(to, newest)
			total += len(mg.parts[i].c.Items)
		}
	}
	if want <= 0 || total <= want {
		return
	}
	// The latest start with at least want items from it on.
	at := func(p storedPart, t int64) int {
		return sort.Search(len(p.c.Items), func(i int) bool { return p.c.Items[i].Time.UnixNano() < t })
	}
	older := sort.Search(int(to-from), func(i int) bool {
		n := 0
		for _, p := range mg.parts {
			n += at(p, to-int64(i))
		}
		return n >= want
	})
	for i := range mg.parts {
		c := &mg.parts[i].c
		if n := at(mg.parts[i], to-int64(older)); n < len(c.Items) {
			c.Items, c.More = c.Items[:n], true
		}
	}
}

// reachOf is how many times n stored items a refresh must load to get the
// records that a session of n records now has, the oldest from the time
// oldest. It is 1 when the store has only items. The answers of the
// destinations and the items that two analyzers stored make it higher.
func reachOf(mg merged, n int, oldest time.Time) int {
	need := 0
	for _, p := range mg.parts {
		for _, it := range p.c.Items {
			if it.Time.Before(oldest) {
				break // newest first
			}
			need++
		}
	}
	if need > n {
		need += need / 4 // room for the next refresh
	}
	reach := 1
	for n*reach < need {
		reach *= 2
	}
	return reach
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
//
// ok is false when s needs items that mg does not have. The session then
// stays as it is, and the next loadNew gives more (enough).
func (m *Manager) refresh(s *Session, mg merged) (ok bool) {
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
	oldest := s.fullFromLocked()
	if !s.tail && !m.enough(s, mg, recs, oldest) {
		return false
	}
	s.storedUpdates = us
	sv := mg.saved
	c := Counts{Created: sv.Created, Matched: sv.Matched, Stored: sv.Stored, Skipped: sv.Skipped}
	if b := s.bundle; b != nil {
		c = Counts{b.Created, b.Matched + c.Matched, b.Stored + c.Stored, b.Skipped + c.Skipped}
		recs = append(recs, s.bundledLocked(m.origin)...)
	}
	sortNewest(recs)
	recs = m.limit(s, mg, recs)
	if !oldest.IsZero() {
		s.numberOldLocked(recs, m.origin, oldest)
	}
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
	return true
}

// limit keeps limits.max_items of recs, newest first. Call it with s.mu held.
func (m *Manager) limit(s *Session, mg merged, recs []*Record) []*Record {
	over := len(recs) - len(s.ring)
	switch {
	case over <= 0:
		return recs
	case s.def().Limits.StopWhenFull:
		return recs[over:] // the oldest
	}
	recs = recs[:len(s.ring)]
	if !s.tail {
		m.reach[s.def().ID] = reachOf(mg, len(s.ring), recs[len(recs)-1].Captured)
	}
	return recs
}

// enough reports whether a refresh of s can use recs, the records of mg,
// newest first. If not, it sets what the next loadNew gives. oldest is
// fullFromLocked. Call it with s.mu held.
func (m *Manager) enough(s *Session, mg merged, recs []*Record, oldest time.Time) bool {
	id := s.def().ID
	n := len(s.ring)
	if len(recs) < n && mg.more() {
		m.reach[id], m.whole[id] = 2*max(m.reach[id], 1), true
		return false
	}
	// The newest items of a full session only become newer, so it left out the
	// older ones for good. When items go (two analyzers stored the same
	// event), it needs these older ones again.
	last := min(len(recs), n) - 1
	if !s.def().Limits.StopWhenFull && last >= 0 && recs[last].Captured.Before(oldest) && !m.whole[id] {
		m.whole[id] = true
		return false
	}
	delete(m.whole, id)
	return true
}

// fullFromLocked is the oldest capture time in a full session, zero when the
// session has room. Call with s.mu held.
func (s *Session) fullFromLocked() time.Time {
	if s.size < len(s.ring) {
		return time.Time{}
	}
	oldest := s.at(0).Captured
	for i := range s.size {
		if t := s.at(i).Captured; t.Before(oldest) {
			oldest = t
		}
	}
	return oldest
}

// numberOldLocked gives the new records from before oldest, the start of a
// full session, the numbers below the numbers of the session: they are not
// new items. Call with s.mu held.
func (s *Session) numberOldLocked(recs []*Record, self *storage.Identity, oldest time.Time) {
	low := s.at(s.size - 1).Seq
	for _, r := range recs { // newest first
		if r.stored == 0 && r.origin != self && low > 1 && r.Captured.Before(oldest) {
			low = min(low-1, uint64(max(r.Captured.UnixMicro(), 1)))
			r.stored, r.Seq = r.Seq, low
		}
	}
}

// bundledLocked are the records that came with the bundle of an imported
// capture: only this process (self) has them. Call with s.mu held.
func (s *Session) bundledLocked(self *storage.Identity) []*Record {
	return slices.DeleteFunc(s.recordsLocked(), func(r *Record) bool { return r.origin != self })
}

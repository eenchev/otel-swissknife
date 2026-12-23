package capture

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// persister saves the captures with persist: true to a store and applies
// the retention caps. It reads sessions only through Info and records, so
// it does not depend on how a session keeps its items.
type persister struct {
	// writing makes one write or delete of a capture at a time: a save
	// that runs now cannot bring back a capture that was just deleted.
	writing sync.Mutex

	mu    sync.RWMutex
	store storage.Store
	// saved is what the store has for each capture, to skip saves that
	// change nothing.
	saved map[string]savedState
	// self is the identity of this process: the partition it writes.
	self *storage.Identity
	// base are the counters that the other partitions of each capture
	// had at Load: a partition keeps only the counts of its own writer.
	base map[string]base
	// kept are the captures that had persist: true in this run: when it is
	// switched off, their stored copy goes.
	kept map[string]bool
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

// base are the counters of a session that come from other partitions.
type base struct {
	s *Session
	c Counts
}

// baseOf returns the counters of s that other partitions keep.
func (p *persister) baseOf(s *Session, id string) Counts {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if b, ok := p.base[id]; ok && b.s == s {
		return b.c
	}
	return Counts{}
}

// forget removes a deleted capture (all its partitions) from the store.
func (p *persister) forget(id string) {
	p.writing.Lock()
	defer p.writing.Unlock()
	p.mu.Lock()
	delete(p.saved, id)
	delete(p.base, id)
	delete(p.kept, id)
	store := p.store
	p.mu.Unlock()
	if store != nil {
		if err := store.Delete(id); err != nil {
			slog.Warn("removing a stored capture", "capture", id, "err", err)
		}
	}
}

// SetStore sets where captures with persist: true are kept (nil: not
// kept). The manager takes the identity of the store's writer. Call it
// before Load and before the first Offer.
func (m *Manager) SetStore(st storage.Store) {
	if st != nil {
		m.SetIdentity(st.Writer())
	}
	m.persist.mu.Lock()
	defer m.persist.mu.Unlock()
	m.persist.store, m.persist.saved, m.persist.base = st, map[string]savedState{}, map[string]base{}
	m.persist.kept = map[string]bool{}
}

// SetPersistAll saves every capture, also without persist: true: the
// analyzers of a distributed setup save all results before they move a
// checkpoint (docs/analyzer.md).
func (m *Manager) SetPersistAll(on bool) { m.persistAll.Store(on) }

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

// Save writes every capture with persist: true to the partition of this
// process in the store, within the retention caps. Captures that did not
// change are not written again. Then it applies the retention to the
// other partitions (sweep), also for captures without persist: true that
// have older items in the store.
func (m *Manager) Save() error {
	var list, off []*Session
	all := m.persistAll.Load()
	for _, s := range m.all() {
		switch {
		case s.tail:
		case all || s.def().Persist:
			list = append(list, s)
		default:
			off = append(off, s)
		}
	}
	return m.persist.save(list, off, m)
}

// runs reports whether s still runs (it is not deleted).
func (m *Manager) runs(s *Session) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.sessions[s.def().ID] == s
}

// withParts are the sessions with items from other partitions.
func (p *persister) withParts(list []*Session) []*Session {
	p.mu.RLock()
	defer p.mu.RUnlock()
	var out []*Session
	for _, s := range list {
		if _, ok := p.base[s.def().ID]; ok {
			out = append(out, s)
		}
	}
	return out
}

// drop removes the partitions of a capture that this process owns, when the
// capture had persist: true in this run.
func (p *persister) drop(store storage.Store, id string) error {
	p.writing.Lock()
	defer p.writing.Unlock()
	p.mu.RLock()
	kept := p.kept[id]
	p.mu.RUnlock()
	if !kept {
		return nil
	}
	parts, err := store.Partitions(id)
	if err != nil {
		return err
	}
	for _, ps := range parts {
		if store.Owns(ps.Part) {
			if err := store.DeletePartition(id, ps.Part); err != nil {
				return err
			}
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.kept, id)
	delete(p.saved, id)
	delete(p.base, id)
	return nil
}

// save saves the captures of m in list, and removes the stored copy of those
// in off whose persist was switched off. It holds encoding while it encodes.
func (p *persister) save(list, off []*Session, m *Manager) error {
	store := p.getStore()
	if store == nil {
		return nil
	}
	maxAge, maxBytes := p.retention()
	p.mu.RLock()
	self := p.self
	p.mu.RUnlock()
	caps, err := p.encode(list, maxAge, self, m)
	if err != nil {
		return err
	}
	capSize(caps, maxBytes)
	var errs []error
	for i, c := range caps {
		if err := p.saveOne(store, c, func() bool { return m.runs(list[i]) }); err != nil {
			errs = append(errs, err)
		}
	}
	for _, s := range off {
		if err := p.drop(store, s.def().ID); err != nil {
			errs = append(errs, err)
		}
	}
	if err := p.sweep(store, append(list, p.withParts(off)...), *self, maxAge, maxBytes); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func (p *persister) encode(
	list []*Session, maxAge time.Duration, self *storage.Identity, m *Manager,
) ([]storage.Capture, error) {
	m.deliveries.encoding.Lock()
	defer m.deliveries.encoding.Unlock()
	caps := make([]storage.Capture, 0, len(list))
	for _, s := range list {
		// Before the items: an update has a lower seq than the items that
		// come after it.
		s.answered(&m.seq)
		c, err := encodeSession(s, maxAge, self, p.baseOf(s, s.def().ID))
		if err != nil {
			return nil, err
		}
		caps = append(caps, c)
	}
	return caps, nil
}

// saveOne writes a capture that changed and that still runs.
func (p *persister) saveOne(store storage.Store, c storage.Capture, runs func() bool) error {
	p.writing.Lock()
	defer p.writing.Unlock()
	st := stateOf(c)
	p.mu.RLock()
	same := p.saved[c.ID] == st
	p.mu.RUnlock()
	if same || !runs() {
		return nil
	}
	if err := store.Save(c); err != nil {
		p.savesFailed.Add(1)
		return err
	}
	p.savesOK.Add(1)
	p.mu.Lock()
	p.saved[c.ID], p.kept[c.ID] = st, true
	p.mu.Unlock()
	return nil
}

// own reports whether this process (self) captured the record. A record
// loaded from another partition stays in that partition. A nil self owns
// all records.
func own(r *Record, self *storage.Identity) bool {
	return self == nil || r.origin == nil || r.origin == self || *r.origin == *self
}

// encodeSession encodes the records of this process (self) not older than
// maxAge (0: all), with the counters less the counters that other
// partitions keep (b).
func encodeSession(s *Session, maxAge time.Duration, self *storage.Identity, b Counts) (storage.Capture, error) {
	info := s.Info()
	meta, err := json.Marshal(savedSession{
		Spec: info.Definition, Created: info.Created,
		Matched: less(info.Matched, b.Matched), Stored: less(info.Stored, b.Stored), Skipped: less(info.Skipped, b.Skipped),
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
	last := &lastRequest{}
	for _, r := range s.records() {
		if r.Captured.Before(cutoff) {
			break // newest first: the rest are older
		}
		if !own(r, self) {
			continue
		}
		it := storage.Item{Seq: r.Seq, Time: r.Captured, Source: r, Size: int(atomic.LoadInt32(&r.size))}
		if it.Size == 0 { // new: the caps need its size
			b, err := r.encode(last)
			if err != nil {
				slog.Warn("skipping a capture item that does not encode", "capture", info.ID, "err", err)
				continue
			}
			it.Data = b
			atomic.StoreInt32(&r.size, int32(min(len(b), math.MaxInt32)))
		}
		c.Items = append(c.Items, it)
	}
	oldest := uint64(math.MaxUint64)
	if n := len(c.Items); n > 0 {
		oldest = c.Items[n-1].Seq
	}
	if us := s.updateItems(oldest, cutoff); len(us) > 0 {
		c.Items = append(c.Items, us...)
		slices.SortFunc(c.Items, func(a, b storage.Item) int { return cmp.Compare(b.Seq, a.Seq) })
	}
	return c, nil
}

// less is a - b, at least 0.
func less(a, b uint64) uint64 {
	if a < b {
		return 0
	}
	return a - b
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
			total += caps[c].Items[i].Bytes()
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
		total -= caps[r.c].Items[r.i].Bytes()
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
			n += it.Bytes()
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

// Load restores stored captures: it combines the partitions of each
// capture. Captures that already exist (e.g. from config) keep their
// definition but get the stored items.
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
	for _, parts := range byCapture(caps) {
		m.restore(parts)
	}
	return nil
}

// byCapture groups the partitions by capture, in the order of the ids.
func byCapture(caps []storage.Capture) [][]storage.Capture {
	var out [][]storage.Capture
	at := map[string]int{}
	for _, c := range caps {
		i, ok := at[c.ID]
		if !ok {
			i = len(out)
			at[c.ID] = i
			out = append(out, nil)
		}
		out[i] = append(out[i], c)
	}
	return out
}

// storedPart is one decoded partition of a stored capture.
type storedPart struct {
	c     storage.Capture
	saved savedSession
}

// merged is one logical capture made from its partitions.
type merged struct {
	saved savedSession // the newest definition; the sums of the counters
	parts []storedPart
	// partial is set when some partitions could not be read.
	partial bool
}

// has reports whether the partition is in mg.
func (mg merged) has(p storage.Part) bool {
	return slices.ContainsFunc(mg.parts, func(x storedPart) bool { return x.c.Origin.Part == p })
}

// more reports whether the store has older items that mg does not have.
func (mg merged) more() bool {
	return slices.ContainsFunc(mg.parts, func(p storedPart) bool { return p.c.More })
}

// merge decodes the metadata of the partitions of one capture. The
// definition with the highest version wins (at the same version, the
// latest boot); the counters are the sums of the partitions. ok is false
// when no metadata decodes.
func merge(parts []storage.Capture) (out merged, ok bool) {
	for _, c := range parts {
		var sv savedSession
		if err := json.Unmarshal(c.Meta, &sv); err != nil {
			slog.Warn("skipping a stored capture partition", "capture", c.ID, "partition", c.Origin.String(), "err", err)
			continue
		}
		out.parts = append(out.parts, storedPart{c: c, saved: sv})
	}
	if len(out.parts) == 0 {
		return out, false
	}
	best := out.parts[0]
	for _, p := range out.parts[1:] {
		v, bv := p.saved.Spec.Version, best.saved.Spec.Version
		if v > bv || (v == bv && p.c.Origin.Boot > best.c.Origin.Boot) {
			best = p
		}
	}
	out.saved = savedSession{Spec: best.saved.Spec, Imported: best.saved.Imported}
	for _, p := range out.parts {
		out.saved.add(p.saved)
	}
	return out, true
}

// add adds the counters of a partition.
func (s *savedSession) add(p savedSession) {
	s.Matched += p.Matched
	s.Stored += p.Stored
	s.Skipped += p.Skipped
	if !p.Created.IsZero() && (s.Created.IsZero() || p.Created.Before(s.Created)) {
		s.Created = p.Created
	}
	if s.Imported == nil {
		s.Imported = p.Imported
	}
}

func (m *Manager) restore(parts []storage.Capture) {
	mg, ok := merge(parts)
	if !ok {
		return
	}
	saved := mg.saved
	s, err := m.Session(saved.Spec.ID)
	if err != nil {
		if _, err := m.Create(saved.Spec); err != nil {
			slog.Warn("skipping a stored capture", "capture", saved.Spec.ID, "err", err)
			return
		}
		s, _ = m.Session(saved.Spec.ID)
	}
	recs, _, others := m.collect(s, mg, nil)
	counts := Counts{Created: saved.Created, Matched: saved.Matched, Stored: saved.Stored, Skipped: saved.Skipped}
	s.restore(recs, counts, saved.Imported)
	m.persist.mu.Lock()
	m.persist.base[saved.Spec.ID] = base{s: s, c: others}
	m.persist.kept[saved.Spec.ID] = s.def().Persist
	m.persist.mu.Unlock()
}

// collect gives the records of all partitions of a capture, newest first,
// and the counters of the partitions of other writers. It leaves out the
// items from before the last clear, and those of another signal: the
// capture had that signal before. have are the records that s has. The
// records have the deliveries that came after them (us).
func (m *Manager) collect(
	s *Session, mg merged, have map[storedKey]*Record,
) (recs []*Record, us map[storedKey]*update, others Counts) {
	us = map[storedKey]*update{}
	cleared := mg.cleared(s.def().Cleared)
	for _, p := range mg.parts {
		if p.c.Origin.Part != m.origin.Part {
			others.Matched, others.Stored, others.Skipped = others.Matched+p.saved.Matched,
				others.Stored+p.saved.Stored, others.Skipped+p.saved.Skipped
		}
		s.partUpdates(p.c, us)
		recs = append(recs, m.decodePart(p.c, mg.saved.Imported != nil, cleared, have)...)
	}
	if mg.partial {
		recs = append(recs, m.unread(s, mg, have, us)...)
	}
	recs = settle(recs, s.def().Signal, mg.saved.Spec.ID)
	applyUpdates(recs, us, time.Now())
	return recs, us, others
}

// unread gives the records of have from the partitions that could not be
// read now, and adds their deliveries to us: a storage error does not remove
// items from Main, nor give them new numbers later.
func (m *Manager) unread(
	s *Session, mg merged, have map[storedKey]*Record, us map[storedKey]*update,
) (recs []*Record) {
	for k, u := range s.storedUpdates {
		if !mg.has(k.part) {
			us[k] = u
		}
	}
	for k, r := range have {
		if r.origin != nil && r.origin != m.origin && !mg.has(k.part) {
			recs = append(recs, r)
		}
	}
	return recs
}

// cleared is the time of the last clear that a partition knows, at least t.
func (mg merged) cleared(t time.Time) time.Time {
	for _, p := range mg.parts {
		if c := p.saved.Spec.Cleared; c.After(t) {
			t = c
		}
	}
	return t
}

// settle makes one list, newest first, of the records of all partitions:
// only those of the signal, each event from one partition.
func settle(recs []*Record, sig model.Signal, capture string) []*Record {
	recs = slices.DeleteFunc(recs, func(r *Record) bool { return r.Signal != sig })
	recs = onePartitionPerEvent(recs, capture)
	sortNewest(recs)
	return recs
}

// onePartitionPerEvent keeps the items of each ingress event from one
// partition only. The delivery of the analyzers is at least once: after
// a lease takeover, the old and the new holder can both save the items of
// one event, each in its own partition. The items of one processing are
// in one partition, thus this drops the second processing and nothing
// else. The partition with the lowest key wins, the same at each load. Its
// items get the answer that only the dropped ones have.
func onePartitionPerEvent(recs []*Record, capture string) []*Record {
	first := map[string]storage.Part{}
	for _, r := range recs {
		if r.EventID == "" || r.origin == nil {
			continue
		}
		if p, ok := first[r.EventID]; !ok || partLess(r.origin.Part, p) {
			first[r.EventID] = r.origin.Part
		}
	}
	out := recs[:0]
	dropped := 0
	answers := map[string]*flow.Delivery{}
	for _, r := range recs {
		if r.EventID != "" && r.origin != nil && r.origin.Part != first[r.EventID] {
			dropped++
			if answers[r.EventID] == nil {
				answers[r.EventID] = r.answer()
			}
			continue
		}
		out = append(out, r)
	}
	if dropped > 0 {
		setAnswers(out, answers)
		slog.Info("dropped the items of events that two analyzers processed", "capture", capture, "items", dropped)
	}
	return out
}

// setAnswers gives the answers, by event, to the records that have none.
func setAnswers(recs []*Record, answers map[string]*flow.Delivery) {
	for _, r := range recs {
		if d := answers[r.EventID]; d != nil && r.loaded != nil && r.answer() == nil {
			r.loaded.delivery.Store(d)
		}
	}
}

func partLess(a, b storage.Part) bool {
	if a.Ingestor != b.Ingestor {
		return a.Ingestor < b.Ingestor
	}
	return a.Boot < b.Boot
}

// decodePart decodes the unexpired records of one partition (all records
// of an imported capture) captured at cleared or later, newest first. They
// share the origin of the partition. A record in have is not decoded
// again: a stored item does not change.
func (m *Manager) decodePart(
	c storage.Capture, imported bool, cleared time.Time, have map[storedKey]*Record,
) []*Record {
	items := c.Items
	var bad int
	if !imported {
		items = m.unexpired(items)
	}
	origin := c.Origin
	recs := make([]*Record, 0, len(items))
	var last json.RawMessage
	var pending bool
	for _, it := range items {
		if it.Time.Before(cleared) {
			continue
		}
		if r := have[storedKey{origin.Part, it.Seq}]; r != nil {
			recs = append(recs, r)
			continue
		}
		if it.Data == nil || isUpdate(it.Data) {
			continue // an earlier refresh left it out (Manager.loadNew)
		}
		r, err := decodeRecord(it.Data)
		if err != nil {
			bad++
			if bad == 1 {
				slog.Warn("skipping the stored capture items that do not decode", "capture", c.ID, "seq", it.Seq, "err", err)
			}
			continue
		}
		r.Seq, r.Captured, r.origin = it.Seq, it.Time, &origin
		// The items of one request come one after the other: keep its record
		// once.
		if req := r.requestJSON(); len(req) > 0 {
			if bytes.Equal(req, last) {
				r.loaded.request, r.loaded.pending = last, pending
			} else {
				r.loaded.pending = r.Status() == flow.StatePending
			}
			last, pending = r.loaded.request, r.loaded.pending
		}
		recs = append(recs, r)
		m.observeSeq(r.Seq)
	}
	return recs
}

// sortNewest sorts records of several partitions newest first: by
// capture time, then by seq.
func sortNewest(recs []*Record) {
	sort.SliceStable(recs, func(i, j int) bool {
		a, b := recs[i], recs[j]
		if !a.Captured.Equal(b.Captured) {
			return a.Captured.After(b.Captured)
		}
		return a.Seq > b.Seq
	})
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

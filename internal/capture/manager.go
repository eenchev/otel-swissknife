package capture

import (
	"cmp"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// ErrNotFound is returned for unknown capture ids.
var ErrNotFound = errors.New("capture not found")

// Sink takes the items of the ingest path. It must not block: no network
// and no disk.
type Sink interface {
	// Offer evaluates the item for every capture of its signal.
	Offer(v *model.View, req *flow.Request)
}

// Manager runs capture definitions on this instance. It keeps the
// definitions in a Catalog, runs each one in its own Session, keeps the
// live tails, and saves the captures with persist: true to a store.
// Managers share nothing: two managers can run the same definition, each
// with its own buffer, counters and sequence numbers.
type Manager struct {
	defs *Catalog
	// persistAll saves the captures without persist: true too.
	persistAll atomic.Bool
	// seq numbers the records of this manager.
	seq atomic.Uint64
	// origin is the identity of this process, shared by the records it
	// captures. Set it (SetIdentity) before the first Offer.
	origin *storage.Identity
	// persist saves and loads the captures with persist: true.
	persist persister
	// deliveries are the answers of the destinations of the ingestors.
	deliveries deliveries
	// refreshing makes one Refresh at a time.
	refreshing sync.Mutex
	// viewed are the sessions at the last Refresh.
	viewed map[string]viewed
	// reach is how many times limits.max_items stored items a Refresh loads
	// of a capture (reachOf), when it is more than 1.
	reach map[string]int
	// whole are the captures whose items all come with data in this Refresh.
	whole map[string]bool

	mu       sync.RWMutex
	sessions map[string]*Session
	tails    map[model.Signal]*Session
	// bySignal is the live tail and the sessions of each signal, for
	// Offer. It is made again (under mu) at each change of the sessions,
	// so Offer takes no lock.
	bySignal atomic.Pointer[map[model.Signal][]*Session]
}

var _ Sink = (*Manager)(nil)

// TailID returns the id of a signal's live tail.
func TailID(s model.Signal) string { return "tail-" + string(s) }

// isTailID reports whether id is the id of the live tail of a signal.
func isTailID(id string) bool {
	for _, sig := range model.AllSignals {
		if id == TailID(sig) {
			return true
		}
	}
	return false
}

// NewManager creates a manager with a live tail of tailSize items per
// signal. dataDir, when set, keeps captures with persist: true in files
// there (see SetStore for other stores).
func NewManager(tailSize int, dataDir string) *Manager {
	m := &Manager{
		defs: NewCatalog(), sessions: map[string]*Session{}, tails: map[model.Signal]*Session{},
		reach: map[string]int{}, whole: map[string]bool{},
	}
	m.persist.saved, m.persist.base = map[string]savedState{}, map[string]base{}
	m.persist.kept = map[string]bool{}
	id, _ := storage.NewIdentity("", "") // never fails without a data directory
	m.SetIdentity(id)
	if dataDir != "" {
		m.persist.store = storage.NewFile(filepath.Join(dataDir, "captures"), id)
	}
	if tailSize <= 0 {
		tailSize = defaultMaxItems
	}
	for _, sig := range model.AllSignals {
		s, _ := newSession(Definition{ID: TailID(sig), Name: "Live tail", Signal: sig, Limits: Limits{MaxItems: tailSize}})
		s.tail = true
		m.tails[sig] = s
	}
	m.index()
	return m
}

// SetIdentity sets the identity of this process (see storage.Identity).
// Call it before the first Offer. SetStore sets the identity of the
// store's writer.
func (m *Manager) SetIdentity(id storage.Identity) {
	m.origin = &id
	m.persist.mu.Lock()
	m.persist.self = m.origin
	m.persist.mu.Unlock()
}

// Identity returns the identity of this process.
func (m *Manager) Identity() storage.Identity { return *m.origin }

// index makes bySignal again. Call with m.mu held, or before m is shared.
func (m *Manager) index() {
	idx := make(map[model.Signal][]*Session, len(m.tails))
	for sig, t := range m.tails {
		idx[sig] = append(idx[sig], t)
	}
	for _, s := range m.sessions {
		sig := s.def().Signal
		idx[sig] = append(idx[sig], s)
	}
	m.bySignal.Store(&idx)
}

// Create adds a definition and starts its session.
func (m *Manager) Create(d Definition) (Info, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, err := m.defs.Create(d)
	if err != nil {
		return Info{}, err
	}
	s, err := newSession(d)
	if err != nil {
		_ = m.defs.Delete(d.ID)
		return Info{}, err
	}
	m.sessions[d.ID] = s
	m.index()
	return s.Info(), nil
}

// Update replaces a capture's definition. The session keeps its items and
// counters when the signal is unchanged; a new signal starts a new session.
func (m *Manager) Update(id string, d Definition) (Info, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, err := m.defs.Update(id, d)
	if err != nil {
		return Info{}, err
	}
	return m.run(d)
}

// run applies d to its session, or starts a new session for a new signal.
// Call with m.mu held.
func (m *Manager) run(d Definition) (Info, error) {
	s := m.sessions[d.ID]
	if s.def().Signal == d.Signal {
		if err := s.apply(d); err != nil {
			return Info{}, err
		}
		return s.Info(), nil
	}
	s, err := newSession(d)
	if err != nil {
		return Info{}, err
	}
	m.sessions[d.ID] = s
	m.index()
	return s.Info(), nil
}

// Delete removes a capture (and its stored copy, if any).
func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	if err := m.defs.Delete(id); err != nil {
		m.mu.Unlock()
		return err
	}
	delete(m.sessions, id)
	m.index()
	m.mu.Unlock()
	m.persist.forget(id)
	return nil
}

// Definition returns the definition of a capture (not of a live tail).
func (m *Manager) Definition(id string) (Definition, error) { return m.defs.Get(id) }

// Definitions returns the definitions of all captures, oldest first. Live
// tails are not definitions: each instance has its own.
func (m *Manager) Definitions() []Definition { return m.defs.List() }

// Session returns a capture or live tail by id.
func (m *Manager) Session(id string) (*Session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if s, ok := m.sessions[id]; ok {
		return s, nil
	}
	for _, t := range m.tails {
		if t.def().ID == id {
			return t, nil
		}
	}
	return nil, ErrNotFound
}

// SetPaused pauses or resumes a capture: a change of its definition. A
// live tail has no stored definition; only its session changes.
func (m *Manager) SetPaused(id string, paused bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, err := m.defs.Get(id); err == nil {
		d.Paused = paused
		if d, err = m.defs.Update(id, d); err != nil {
			return err
		}
		_, err = m.run(d)
		return err
	}
	for _, t := range m.tails {
		if d := t.Definition(); d.ID == id {
			d.Paused = paused
			return t.apply(d)
		}
	}
	return ErrNotFound
}

// Clear removes the items of a capture, also those in the store: its
// definition gets the time (Definition.Cleared), and no instance loads
// older items. A live tail has only its buffer.
func (m *Manager) Clear(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, err := m.defs.Clear(id, time.Now()); err == nil {
		if _, err := m.run(d); err != nil {
			return err
		}
		m.sessions[id].clear()
		return nil
	}
	for _, t := range m.tails {
		if d := t.Definition(); d.ID == id {
			d.Cleared = time.Now() // Main gets no older item again
			err := t.apply(d)
			t.clear()
			return err
		}
	}
	return ErrNotFound
}

// List returns all captures (optionally of one signal), live tails first.
func (m *Manager) List(sig model.Signal) []Info {
	var out []Info
	for _, s := range m.all() {
		if sig == "" || s.def().Signal == sig {
			out = append(out, s.Info())
		}
	}
	return out
}

// Traffic are the counters of one capture for the self-metrics.
type Traffic struct {
	ID     string       `json:"id"`
	Signal model.Signal `json:"signal"`
	// Matched is the items that matched the filter, Buffered the items that
	// the capture holds now.
	Matched  uint64 `json:"matched"`
	Buffered int    `json:"buffered"`
	// Rate is the items per second of the last RateWindow.
	Rate float64 `json:"rate"`
}

// Traffic returns the counters of each live tail and capture.
func (m *Manager) Traffic() []Traffic {
	all := m.all()
	out := make([]Traffic, len(all))
	for i, s := range all {
		info := s.Info()
		out[i] = Traffic{info.ID, info.Signal, info.Matched, info.Buffered, s.Rate(Query{})}
	}
	return out
}

// all returns the live tails, then the captures in the order they were
// made.
func (m *Manager) all() []*Session {
	defs := m.defs.List()
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*Session, 0, len(m.tails)+len(defs))
	for _, sig := range model.AllSignals {
		if t, ok := m.tails[sig]; ok {
			out = append(out, t)
		}
	}
	for _, d := range defs {
		if s, ok := m.sessions[d.ID]; ok {
			out = append(out, s)
		}
	}
	return out
}

// FindTrace returns the items of one trace from every capture and live
// tail, all signals, each item once, oldest first.
func (m *Manager) FindTrace(traceID string, limit int) []*Record {
	seen := map[storedKey]bool{}
	out := []*Record{}
	for _, s := range m.all() {
		for _, r := range s.Find(Query{TraceID: traceID, Limit: limit}).Items {
			if k := r.key(); !seen[k] && len(out) < limit {
				seen[k] = true
				out = append(out, r)
			}
		}
	}
	slices.SortFunc(out, func(a, b *Record) int {
		return cmp.Or(a.Captured.Compare(b.Captured), cmp.Compare(a.Seq, b.Seq))
	})
	return out
}

// Offer evaluates every session of the item's signal. The record is built
// at most once and shared between sessions.
func (m *Manager) Offer(v *model.View, req *flow.Request) {
	var rec *Record
	var reqID uint64
	if req != nil {
		reqID = req.ID
	}
	for _, s := range (*m.bySignal.Load())[v.Signal] {
		c := s.cur.Load()
		if !s.wants(c, v, reqID) {
			continue
		}
		if rec == nil {
			rec = newRecord(m.seq.Add(1), v, req, keepsView(v, s.tail))
			rec.origin = m.origin
		}
		if !keepsView(v, s.tail) {
			rec = rec.packed(v)
		}
		if r := c.sampler.ratio(); r < 1 {
			// Records are shared between sessions; copy to carry this
			// session's ratio.
			cp := *rec
			cp.SampleRatio = r
			s.add(&cp)
			m.deliveries.wait(s, &cp, req)
			continue
		}
		s.add(rec)
		m.deliveries.wait(s, rec, req)
	}
}

// observeSeq makes the next sequence numbers larger than n, for records
// loaded from the store.
func (m *Manager) observeSeq(n uint64) {
	for {
		cur := m.seq.Load()
		if n <= cur || m.seq.CompareAndSwap(cur, n) {
			return
		}
	}
}

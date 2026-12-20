package capture

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"regexp"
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

// Manager owns the capture sessions and the live tails.
type Manager struct {
	mu       sync.RWMutex
	sessions map[string]*Session
	order    []string
	tails    map[model.Signal]*Session
	// store keeps captures with persist: true; nil for none.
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

// SetRetention caps the persisted items: items older than maxAge, and
// the oldest items past maxBytes in all files, are not saved. Zero means
// no cap.
func (m *Manager) SetRetention(maxAge time.Duration, maxBytes int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.maxAge, m.maxBytes = maxAge, maxBytes
}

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
	m := &Manager{sessions: map[string]*Session{}, tails: map[model.Signal]*Session{}, saved: map[string]savedState{}}
	if dataDir != "" {
		m.store = storage.NewFile(filepath.Join(dataDir, "captures"))
	}
	if tailSize <= 0 {
		tailSize = defaultMaxItems
	}
	for _, sig := range model.AllSignals {
		s, _ := newSession(Spec{ID: TailID(sig), Name: "Live tail", Signal: sig, Limits: Limits{MaxItems: tailSize}})
		s.tail = true
		m.tails[sig] = s
	}
	return m
}

// idRe: an id is also a folder name of the capture store, so it cannot
// start with a dot ("." and ".." are not ids).
var idRe = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.-]{0,63}$`)

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Create adds a capture session.
func (m *Manager) Create(spec Spec) (Info, error) {
	if spec.ID == "" {
		spec.ID = newID()
	}
	if !idRe.MatchString(spec.ID) {
		return Info{}, fmt.Errorf("id must match %s", idRe)
	}
	s, err := newSession(spec)
	if err != nil {
		return Info{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sessions[spec.ID]; ok || isTailID(spec.ID) {
		return Info{}, fmt.Errorf("capture %q already exists", spec.ID)
	}
	m.sessions[spec.ID] = s
	m.order = append(m.order, spec.ID)
	return s.Info(), nil
}

// Update replaces a capture's definition, keeping its buffered items when
// the signal and size are unchanged.
func (m *Manager) Update(id string, spec Spec) (Info, error) {
	spec.ID = id
	s, err := newSession(spec)
	if err != nil {
		return Info{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	old, ok := m.sessions[id]
	if !ok {
		return Info{}, ErrNotFound
	}
	if old.spec.Signal == s.spec.Signal {
		s.load(old.records())
		s.mu.Lock()
		s.matched, s.stored, s.skipped, s.created = old.matched, old.stored, old.skipped, old.created
		s.imported = old.imported
		s.mu.Unlock()
	}
	m.sessions[id] = s
	return s.Info(), nil
}

// Delete removes a capture (and its file on disk, if any).
func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sessions[id]; !ok {
		return ErrNotFound
	}
	delete(m.sessions, id)
	for i, x := range m.order {
		if x == id {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
	delete(m.saved, id)
	if m.store != nil {
		if err := m.store.Delete(id); err != nil {
			slog.Warn("removing a stored capture", "capture", id, "err", err)
		}
	}
	return nil
}

// Session returns a capture or live tail by id.
func (m *Manager) Session(id string) (*Session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if s, ok := m.sessions[id]; ok {
		return s, nil
	}
	for _, t := range m.tails {
		if t.spec.ID == id {
			return t, nil
		}
	}
	return nil, ErrNotFound
}

// Tail returns the live tail of a signal.
func (m *Manager) Tail(sig model.Signal) *Session { return m.tails[sig] }

// SetPaused pauses or resumes a capture.
func (m *Manager) SetPaused(id string, paused bool) error {
	s, err := m.Session(id)
	if err != nil {
		return err
	}
	s.setPaused(paused)
	return nil
}

// Clear empties a capture's buffer.
func (m *Manager) Clear(id string) error {
	s, err := m.Session(id)
	if err != nil {
		return err
	}
	s.clear()
	return nil
}

// List returns all captures (optionally of one signal), live tails first.
func (m *Manager) List(sig model.Signal) []Info {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []Info
	for _, s := range model.AllSignals {
		if sig == "" || sig == s {
			out = append(out, m.tails[s].Info())
		}
	}
	for _, id := range m.order {
		s := m.sessions[id]
		if sig == "" || s.spec.Signal == sig {
			out = append(out, s.Info())
		}
	}
	return out
}

// FindTrace returns the items of one trace from every capture and live
// tail, all signals, each item once, oldest first.
func (m *Manager) FindTrace(traceID string, limit int) []*Record {
	m.mu.RLock()
	sessions := make([]*Session, 0, len(m.order)+len(m.tails))
	for _, s := range model.AllSignals {
		sessions = append(sessions, m.tails[s])
	}
	for _, id := range m.order {
		sessions = append(sessions, m.sessions[id])
	}
	m.mu.RUnlock()
	seen := map[uint64]bool{}
	out := []*Record{}
	for _, s := range sessions {
		for _, r := range s.Find(Query{TraceID: traceID, Limit: limit}).Items {
			if !seen[r.Seq] && len(out) < limit {
				seen[r.Seq] = true
				out = append(out, r)
			}
		}
	}
	slices.SortFunc(out, func(a, b *Record) int { return cmp.Compare(a.Seq, b.Seq) })
	return out
}

// Offer evaluates every session of the item's signal. The record is built
// at most once and shared between sessions.
func (m *Manager) Offer(v *model.View, req *flow.Request) {
	m.mu.RLock()
	sessions := make([]*Session, 0, len(m.order)+1)
	sessions = append(sessions, m.tails[v.Signal])
	for _, id := range m.order {
		if s := m.sessions[id]; s.spec.Signal == v.Signal {
			sessions = append(sessions, s)
		}
	}
	m.mu.RUnlock()
	var rec *Record
	var reqID uint64
	if req != nil {
		reqID = req.ID
	}
	for _, s := range sessions {
		if !s.wants(v, reqID) {
			continue
		}
		if rec == nil {
			rec = newRecord(v, req)
		}
		if r := s.sampler.ratio(); r < 1 {
			// Records are shared between sessions; copy to carry this
			// session's ratio.
			cp := *rec
			cp.SampleRatio = r
			s.add(&cp)
			continue
		}
		s.add(rec)
	}
}

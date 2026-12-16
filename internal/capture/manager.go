package capture

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// ErrNotFound is returned for unknown capture ids.
var ErrNotFound = errors.New("capture not found")

// Manager owns the capture sessions and the live tails.
type Manager struct {
	mu       sync.RWMutex
	sessions map[string]*Session
	order    []string
	tails    map[model.Signal]*Session
	dataDir  string
	// retention caps the items on disk; zero values mean no cap.
	maxAge   time.Duration
	maxBytes int64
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

// NewManager creates a manager with a live tail of tailSize items per
// signal. dataDir, when set, enables on-disk persistence of captures with
// persist: true.
func NewManager(tailSize int, dataDir string) *Manager {
	m := &Manager{sessions: map[string]*Session{}, tails: map[model.Signal]*Session{}, dataDir: dataDir}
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

var idRe = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)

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
	if _, ok := m.sessions[spec.ID]; ok || spec.ID == TailID(spec.Signal) {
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
	if m.dataDir != "" {
		_ = os.Remove(filepath.Join(m.dataDir, "captures", id+".json"))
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

// --- persistence ---

type savedSession struct {
	Spec    Spec      `json:"spec"`
	Created time.Time `json:"created"`
	Matched uint64    `json:"matched"`
	Stored  uint64    `json:"stored"`
	Skipped uint64    `json:"skipped"`
	Records []*Record `json:"records"` // newest first
}

// Save writes every capture with persist: true to the data directory,
// within the retention caps.
func (m *Manager) Save() error {
	if m.dataDir == "" {
		return nil
	}
	dir := filepath.Join(m.dataDir, "captures")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	m.mu.RLock()
	var list []*Session
	for _, id := range m.order {
		if s := m.sessions[id]; s.spec.Persist {
			list = append(list, s)
		}
	}
	maxAge, maxBytes := m.maxAge, m.maxBytes
	m.mu.RUnlock()
	files := make([]savedFile, 0, len(list))
	for _, s := range list {
		files = append(files, encodeSession(s, maxAge))
	}
	capSize(files, maxBytes)
	var errs []error
	for _, f := range files {
		if err := f.write(dir); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// savedFile is one capture, encoded for the disk.
type savedFile struct {
	info     Info
	records  []encodedRecord // newest first
	overhead int64           // the size of the file without records
}

type encodedRecord struct {
	captured time.Time
	data     []byte
	drop     bool
}

// encodeSession encodes the records not older than maxAge (0: all).
func encodeSession(s *Session, maxAge time.Duration) savedFile {
	f := savedFile{info: s.Info()}
	cutoff := time.Time{}
	if maxAge > 0 {
		cutoff = time.Now().Add(-maxAge)
	}
	for _, r := range s.records() {
		if r.Captured.Before(cutoff) {
			break // newest first: the rest are older
		}
		b, err := json.Marshal(r.saved())
		if err != nil {
			slog.Warn("skipping a capture item that does not encode", "capture", f.info.ID, "err", err)
			continue
		}
		f.records = append(f.records, encodedRecord{captured: r.Captured, data: b})
	}
	if empty, err := (savedFile{info: f.info}).marshal(); err == nil {
		f.overhead = int64(len(empty))
	}
	return f
}

// capSize marks the oldest records of all files as dropped until the
// total size is at most maxBytes (0: no cap).
func capSize(files []savedFile, maxBytes int64) {
	if maxBytes <= 0 {
		return
	}
	var total int64
	var all []*encodedRecord
	for i := range files {
		total += files[i].overhead
		for j := range files[i].records {
			r := &files[i].records[j]
			total += int64(len(r.data)) + 1
			all = append(all, r)
		}
	}
	if total <= maxBytes {
		return
	}
	sort.Slice(all, func(i, j int) bool { return all[i].captured.Before(all[j].captured) })
	for _, r := range all {
		if total <= maxBytes {
			break
		}
		r.drop = true
		total -= int64(len(r.data)) + 1
	}
}

func (f savedFile) write(dir string) error {
	data, err := f.marshal()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, f.info.ID+".json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (f savedFile) marshal() ([]byte, error) {
	recs := make([]json.RawMessage, 0, len(f.records))
	for _, r := range f.records {
		if !r.drop {
			recs = append(recs, r.data)
		}
	}
	return json.Marshal(struct {
		savedSession
		Records []json.RawMessage `json:"records"`
	}{savedSession{
		Spec: f.info.Spec, Created: f.info.Created, Matched: f.info.Matched,
		Stored: f.info.Stored, Skipped: f.info.Skipped,
	}, recs})
}

// Load restores persisted captures from the data directory. Captures that
// already exist (e.g. from config) keep their definition but get the saved
// items.
func (m *Manager) Load() error {
	if m.dataDir == "" {
		return nil
	}
	files, _ := filepath.Glob(filepath.Join(m.dataDir, "captures", "*.json"))
	sort.Strings(files)
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		var saved savedSession
		if err := json.Unmarshal(data, &saved); err != nil {
			slog.Warn("skipping unreadable capture file", "file", f, "err", err)
			continue
		}
		s, err := m.Session(saved.Spec.ID)
		if err != nil {
			if _, err := m.Create(saved.Spec); err != nil {
				slog.Warn("skipping capture file", "file", f, "err", err)
				continue
			}
			s, _ = m.Session(saved.Spec.ID)
		}
		s.load(m.unexpired(saved.Records))
		s.mu.Lock()
		s.matched, s.stored, s.skipped, s.created = saved.Matched, saved.Stored, saved.Skipped, saved.Created
		s.mu.Unlock()
		for _, r := range saved.Records {
			for {
				cur := seq.Load()
				if r.Seq <= cur || seq.CompareAndSwap(cur, r.Seq) {
					break
				}
			}
		}
	}
	return nil
}

// unexpired returns the records (newest first) not older than the
// retention age.
func (m *Manager) unexpired(recs []*Record) []*Record {
	m.mu.RLock()
	maxAge := m.maxAge
	m.mu.RUnlock()
	if maxAge <= 0 {
		return recs
	}
	cutoff := time.Now().Add(-maxAge)
	for i, r := range recs {
		if r.Captured.Before(cutoff) {
			return recs[:i]
		}
	}
	return recs
}

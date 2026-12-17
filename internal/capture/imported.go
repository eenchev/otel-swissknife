package capture

import (
	"encoding/json"
	"fmt"
	"time"
)

// Imported tells where the items of an imported capture come from: a
// capture bundle (see package bundle).
type Imported struct {
	// Bundled is when the bundle was made.
	Bundled time.Time `json:"bundled"`
	// From is the version of otel-swissknife that made the bundle.
	From string `json:"from,omitempty"`
	// Redacted is true when the bundle has masked values.
	Redacted bool `json:"redacted"`
	// Masked counts the values that the redaction masked.
	Masked int `json:"masked"`
}

// Counts are the counters of a capture, as a bundle keeps them.
type Counts struct {
	Created time.Time `json:"created"`
	Matched uint64    `json:"matched"`
	Stored  uint64    `json:"stored"`
	Skipped uint64    `json:"skipped"`
}

// Records returns the buffered records, newest first.
func (s *Session) Records() []*Record { return s.records() }

// Saved encodes the record with its OTLP data, as the store and the
// bundles keep it. UnmarshalJSON reads it back.
func (r *Record) Saved() ([]byte, error) { return json.Marshal(r.saved()) }

// MaxImport is the largest number of items of one imported capture.
const MaxImport = 1_000_000

// Import makes a new paused capture with the records (newest first). The
// records get new sequence numbers. The spec gets a new id, and it is not
// persisted.
func (m *Manager) Import(spec Spec, recs []*Record, counts Counts, from Imported) (Info, error) {
	if len(recs) > MaxImport {
		return Info{}, fmt.Errorf("a bundle can have at most %d items", MaxImport)
	}
	for _, r := range recs {
		if r.Signal != spec.Signal {
			return Info{}, fmt.Errorf("item %d is %s, not %s", r.Seq, r.Signal, spec.Signal)
		}
	}
	spec.ID, spec.Paused, spec.Persist = "", true, false
	spec.Limits.MaxItems = max(spec.Limits.MaxItems, len(recs))
	info, err := m.Create(spec)
	if err != nil {
		return Info{}, err
	}
	s, err := m.Session(info.ID)
	if err != nil {
		return Info{}, err
	}
	for i := len(recs) - 1; i >= 0; i-- {
		recs[i].Seq = seq.Add(1)
	}
	s.load(recs)
	s.mu.Lock()
	s.matched, s.stored, s.skipped = counts.Matched, counts.Stored, counts.Skipped
	if !counts.Created.IsZero() {
		s.created = counts.Created
	}
	s.imported = &from
	s.mu.Unlock()
	return s.Info(), nil
}

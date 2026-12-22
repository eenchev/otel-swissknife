package capture

import (
	"encoding/json"
	"fmt"
	"slices"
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

// Saved encodes the record with its content and its OTLP data, as the
// bundles keep it. UnmarshalJSON reads it back.
func (r *Record) Saved() ([]byte, error) { return json.Marshal(r.saved()) }

// MaxImport is the largest number of items of one imported capture.
const MaxImport = 1_000_000

// Import makes a new paused capture with the records (newest first). The
// records get new sequence numbers. The definition gets a new id, and it
// is not persisted.
func (m *Manager) Import(d Definition, recs []*Record, counts Counts, from Imported) (Info, error) {
	if len(recs) > MaxImport {
		return Info{}, fmt.Errorf("a bundle can have at most %d items", MaxImport)
	}
	for _, r := range recs {
		if r.Signal != d.Signal {
			return Info{}, fmt.Errorf("item %d is %s, not %s", r.Seq, r.Signal, d.Signal)
		}
	}
	d.ID, d.Paused, d.Persist, d.Cleared = "", true, false, time.Time{}
	d.Limits.MaxItems = max(d.Limits.MaxItems, len(recs))
	info, err := m.Create(d)
	if err != nil {
		return Info{}, err
	}
	s, err := m.Session(info.ID)
	if err != nil {
		return Info{}, err
	}
	for i := len(recs) - 1; i >= 0; i-- {
		recs[i].Seq, recs[i].origin = m.seq.Add(1), m.origin
	}
	s.restore(recs, counts, &from)
	return s.Info(), nil
}

// Shared returns the definitions that the analyzers of Main need. The items
// of an imported capture are only in this process: its definition stays here
// too, until the user resumes the capture.
func (m *Manager) Shared() []Definition {
	return slices.DeleteFunc(m.Definitions(), func(d Definition) bool {
		s, err := m.Session(d.ID)
		return err == nil && s.importOnly()
	})
}

// importOnly reports whether s has only the items of its bundle: it is
// imported and was never resumed.
func (s *Session) importOnly() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.imported != nil && s.bundle == nil
}

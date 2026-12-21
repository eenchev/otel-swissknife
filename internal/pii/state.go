package pii

import (
	"maps"

	"github.com/eenchev/otel-swissknife/internal/findings"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// State is what a durable snapshot keeps of a scanner: the findings, with
// their masked examples, and the scanned counts
// (docs/analyzer.md#durable-findings). The totals of the self-metrics
// stay in the process.
type State struct {
	Findings findings.State[string, Finding] `json:"findings"`
	Scanned  map[model.Signal]uint64         `json:"scanned"`
}

// MaxRows is the most findings that New keeps.
const MaxRows = maxFindings

// NewSized returns an empty scanner that keeps at most rows findings.
func NewSized(rows int) *Scanner {
	s := New()
	s.rows = findings.New[string, Finding](max(rows, 1))
	return s
}

// State returns a copy of the state.
func (s *Scanner) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return State{Findings: s.rows.State(), Scanned: maps.Clone(s.scanned)}
}

// Restore replaces the findings and the scanned counts with st.
func (s *Scanner) Restore(st State) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows.Restore(st.Findings)
	s.scanned = maps.Clone(st.Scanned)
	if s.scanned == nil {
		s.scanned = map[model.Signal]uint64{}
	}
}

// Usage tells how full the finding table is.
func (s *Scanner) Usage() findings.Usage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rows.Usage()
}

// AddTotals adds the totals of o to s.
func (s *Scanner) AddTotals(o *Scanner) {
	o.mu.Lock()
	t := findings.CloneNested(o.totals)
	o.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	findings.AddNested(s.totals, t)
}

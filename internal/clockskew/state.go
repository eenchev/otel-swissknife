package clockskew

import (
	"github.com/eenchev/otel-swissknife/internal/findings"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// State is what a durable snapshot keeps of a tracker: the sources, the
// sums of their offsets, and the items without a time
// (docs/analyzer.md#durable-findings).
type State struct {
	Sources findings.State[string, Source] `json:"sources"`
	// SumMs are the offset sums of the sources, for their averages.
	SumMs  map[string]float64 `json:"sum_ms"`
	NoTime uint64             `json:"no_time"`
}

// MaxRows is the most sources that New keeps.
const MaxRows = maxSources

// NewSized returns a tracker that keeps at most rows sources.
func NewSized(rows int) *Tracker {
	t := New()
	t.rows = max(rows, 1)
	t.sources = findings.New[string, Source](t.rows)
	return t
}

// State returns a copy of the state.
func (t *Tracker) State() State {
	t.mu.Lock()
	defer t.mu.Unlock()
	st := State{Sources: t.sources.State(), SumMs: map[string]float64{}, NoTime: t.noTime}
	for k, r := range st.Sources.Rows {
		st.SumMs[k] = r.sumMs
	}
	return st
}

// Restore replaces the sources with st.
func (t *Tracker) Restore(st State) {
	for k, r := range st.Sources.Rows {
		r.sumMs = st.SumMs[k]
		st.Sources.Rows[k] = r
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sources.Restore(st.Sources)
	t.noTime = st.NoTime
}

// Usage tells how full the source table is.
func (t *Tracker) Usage() findings.Usage {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.sources.Usage()
}

// AddTotals adds the totals of o to t.
func (t *Tracker) AddTotals(o *Tracker) {
	o.mu.Lock()
	add := map[model.Signal][2]uint64{}
	for s, v := range o.totals {
		add[s] = *v
	}
	o.mu.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	for s, v := range add {
		if t.totals[s] == nil {
			t.totals[s] = &[2]uint64{}
		}
		t.totals[s][0] += v[0]
		t.totals[s][1] += v[1]
	}
}

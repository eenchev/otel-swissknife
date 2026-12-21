package duplicates

import (
	"maps"

	"github.com/eenchev/otel-swissknife/internal/findings"
)

// State is what a durable snapshot keeps of a detector: the sources and
// their counts (docs/analyzer.md#durable-findings). It does not keep the
// window of recent keys: after a restore, a duplicate pair that spans the
// restore is not found, but the kept counts never change.
type State struct {
	Sources   findings.State[string, Source] `json:"sources"`
	Forgotten uint64                         `json:"forgotten"`
}

// MaxRows is the most sources that New keeps.
const MaxRows = maxSources

// NewSized returns a detector that keeps at most rows sources.
func NewSized(rows int) *Detector {
	d := New()
	d.rows = max(rows, 1)
	d.clear()
	return d
}

// State returns a copy of the state.
func (d *Detector) State() State {
	d.mu.Lock()
	defer d.mu.Unlock()
	return State{Sources: d.sources.State(), Forgotten: d.forgotten}
}

// Restore replaces the sources with st. The window of recent keys starts
// empty.
func (d *Detector) Restore(st State) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.clear()
	d.sources.Restore(st.Sources)
	d.forgotten = st.Forgotten
}

// Usage tells how full the source table is.
func (d *Detector) Usage() findings.Usage {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sources.Usage()
}

// AddTotals adds the totals of o to d.
func (d *Detector) AddTotals(o *Detector) {
	o.mu.Lock()
	t := maps.Clone(o.totals)
	o.mu.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	for k, n := range t {
		d.totals[k] += n
	}
}

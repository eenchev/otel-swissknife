package checks

import (
	"maps"

	"github.com/eenchev/otel-swissknife/internal/findings"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// State is what a durable snapshot keeps of a checker: the issues and the
// checked counts (docs/analyzer.md#durable-findings). The rule totals of
// the self-metrics stay in the process.
type State struct {
	Issues  findings.State[string, Issue] `json:"issues"`
	Checked map[model.Signal]uint64       `json:"checked"`
}

// NewSized returns an empty checker that keeps at most rows issues. The
// cardinality limits count the same share of the metrics.
func NewSized(rows int) *Checker {
	c := New()
	c.issues = findings.New[string, Issue](max(rows, 1))
	c.window.rows = max(rows*maxWindowMetrics/maxIssues, 1)
	return c
}

// MaxRows is the most issues that New keeps.
const MaxRows = maxIssues

// State returns a copy of the state.
func (c *Checker) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return State{Issues: c.issues.State(), Checked: maps.Clone(c.checked)}
}

// Restore replaces the issues and the checked counts with st.
func (c *Checker) Restore(st State) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.issues.Restore(st.Issues)
	c.checked = maps.Clone(st.Checked)
	if c.checked == nil {
		c.checked = map[model.Signal]uint64{}
	}
}

// Usage tells how full the issue table is.
func (c *Checker) Usage() findings.Usage {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.issues.Usage()
}

// AddTotals adds the rule totals of o to c: the totals of the
// self-metrics stay when a partition of an analyzer goes.
func (c *Checker) AddTotals(o *Checker) {
	o.mu.Lock()
	hits := findings.CloneNested(o.hits)
	o.mu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	findings.AddNested(c.hits, hits)
}

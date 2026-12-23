package pipeline

import (
	"slices"
	"time"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"

	"github.com/eenchev/otel-swissknife/internal/cardinality"
	"github.com/eenchev/otel-swissknife/internal/checks"
	"github.com/eenchev/otel-swissknife/internal/clockskew"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/duplicates"
	"github.com/eenchev/otel-swissknife/internal/pii"
)

// Detectors is one set of the detectors. A pipeline has one; an analyzer
// adds one for each partition that it holds
// (docs/analyzer.md#durable-findings).
type Detectors struct {
	// Checks has the schema and semantic-convention issues.
	Checks *checks.Checker
	// PII has the personal data and secret findings.
	PII *pii.Scanner
	// Cardinality tracks the series and attribute values of every metric.
	Cardinality *cardinality.Tracker
	// Clock finds services whose clocks do not agree with the proxy.
	Clock *clockskew.Tracker
	// Dups finds items that the proxy receives more than one time.
	Dups *duplicates.Detector
}

// NewDetectors returns a set that keeps 1/share of the rows of the full
// set of each detector, rounded up. Thus share sets together keep at most
// share rows more than one full set.
func NewDetectors(share int) *Detectors {
	share = max(share, 1)
	rows := func(n int) int { return (n + share - 1) / share }
	return &Detectors{
		Checks: checks.NewSized(rows(checks.MaxRows)), PII: pii.NewSized(rows(pii.MaxRows)),
		Cardinality: cardinality.NewSized(rows(cardinality.MaxRows)),
		Clock:       clockskew.NewSized(rows(clockskew.MaxRows)), Dups: duplicates.NewSized(rows(duplicates.MaxRows)),
	}
}

// addTotals adds the totals of the self-metrics of o to d.
func (d *Detectors) addTotals(o *Detectors) {
	d.Checks.AddTotals(o.Checks)
	d.PII.AddTotals(o.PII)
	d.Clock.AddTotals(o.Clock)
	d.Dups.AddTotals(o.Dups)
}

// AddDetectors adds a set to the pipeline: it gets the settings of the
// pipeline, now and on each change, and its totals count in the
// self-metrics.
func (p *Pipeline) AddDetectors(d *Detectors) {
	p.setsMu.Lock()
	defer p.setsMu.Unlock()
	d.Checks.SetLimits(p.Checks.Limits())
	d.Checks.ShareWindow(p.Checks)
	_ = d.Clock.SetSettings(p.Clock.Settings()) // valid: the pipeline has them
	_ = d.Dups.SetSettings(p.Dups.Settings())
	d.Dups.ShareWindow(p.Dups)
	p.sets = append(p.sets, d)
}

// RemoveDetectors removes a set. Its totals stay in the self-metrics.
func (p *Pipeline) RemoveDetectors(d *Detectors) {
	p.setsMu.Lock()
	defer p.setsMu.Unlock()
	i := slices.Index(p.sets, d)
	if i < 0 {
		return
	}
	p.addTotals(d)
	d.Dups.Forget()
	p.sets = slices.Delete(p.sets, i, i+1)
}

// AllDetectors returns the set of the pipeline and the added sets.
func (p *Pipeline) AllDetectors() []*Detectors {
	p.setsMu.Lock()
	defer p.setsMu.Unlock()
	return append([]*Detectors{p.Detectors}, p.sets...)
}

// Added returns the added sets.
func (p *Pipeline) Added() []*Detectors {
	p.setsMu.Lock()
	defer p.setsMu.Unlock()
	return slices.Clone(p.sets)
}

// SetDuplicates sets the window of the duplicate detectors.
func (p *Pipeline) SetDuplicates(c config.Duplicates) error {
	if err := c.Validate(); err != nil {
		return err
	}
	for _, d := range p.lockedAll() {
		_ = d.Dups.SetSettings(c)
	}
	p.setsMu.Unlock()
	return nil
}

// SetClockSkew sets the thresholds of the clock-skew trackers.
func (p *Pipeline) SetClockSkew(c config.ClockSkew) error {
	if err := c.Validate(); err != nil {
		return err
	}
	for _, d := range p.lockedAll() {
		_ = d.Clock.SetSettings(c)
	}
	p.setsMu.Unlock()
	return nil
}

// lockedAll locks the sets and returns them all; the caller unlocks.
// The lock makes a set that is added at the same time get the new
// settings.
func (p *Pipeline) lockedAll() []*Detectors {
	p.setsMu.Lock()
	return append([]*Detectors{p.Detectors}, p.sets...)
}

// detecting is the work of one set on one request; nil does nothing.
type detecting struct {
	d    *Detectors
	recv time.Time
	chk  *checks.Session
	card *cardinality.Session
	scan *pii.Session
	dup  *duplicates.Session
	// seriesOnly leaves out all detectors but the cardinality.
	seriesOnly bool
}

func (d *Detectors) begin(req *flow.Request) *detecting {
	return &detecting{
		d: d, recv: req.Received, chk: d.Checks.Begin(req.Bytes), card: d.Cardinality.Begin(), scan: d.PII.Begin(),
		dup: d.Dups.Begin(req.Received),
	}
}

func (s *detecting) item(v *model.View) {
	if s == nil {
		return
	}
	s.card.Item(v)
	if s.seriesOnly {
		return
	}
	s.chk.Item(v)
	s.scan.Item(v)
	s.dup.Item(v)
	s.d.Clock.Observe(v, s.recv)
}

func (s *detecting) done() {
	if s == nil {
		return
	}
	s.card.Done()
	if s.seriesOnly {
		return
	}
	s.chk.Done()
	s.scan.Done()
	s.dup.Done()
}

// Totals are the counters of the findings of each signal since the start
// of the process, for the self-metrics. A reset does not change them.
type Totals map[model.Signal]SignalTotals

// SignalTotals are the findings of one signal: by kind (PII) and by rule.
type SignalTotals struct {
	PII    map[string]uint64 `json:"pii,omitempty"`
	Limits map[string]uint64 `json:"limits,omitempty"`
	Checks map[string]uint64 `json:"checks,omitempty"`
	// Ahead and Late are the items with a clock skew.
	Ahead      uint64 `json:"ahead,omitempty"`
	Late       uint64 `json:"late,omitempty"`
	Duplicates uint64 `json:"duplicates,omitempty"`
}

// Totals sums the totals of all detector sets.
func (p *Pipeline) Totals() Totals {
	out := Totals{}
	sets := p.AllDetectors()
	for _, sig := range model.AllSignals {
		t := SignalTotals{PII: map[string]uint64{}, Limits: map[string]uint64{}, Checks: map[string]uint64{}}
		for _, d := range sets {
			for k, n := range d.PII.Totals(sig) {
				t.PII[k] += n
			}
			for k, n := range d.Checks.LimitCounts(sig) {
				t.Limits[k] += n
			}
			for k, n := range d.Checks.CheckCounts(sig) {
				t.Checks[k] += n
			}
			a, l := d.Clock.Totals(sig)
			t.Ahead, t.Late, t.Duplicates = t.Ahead+a, t.Late+l, t.Duplicates+d.Dups.Total(sig)
		}
		out[sig] = t
	}
	return out
}

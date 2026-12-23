package cluster

import (
	"context"
	"slices"
	"time"

	"github.com/eenchev/otel-swissknife/internal/arrow"
	"github.com/eenchev/otel-swissknife/internal/cardinality"
	"github.com/eenchev/otel-swissknife/internal/checks"
	"github.com/eenchev/otel-swissknife/internal/clockskew"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/duplicates"
	"github.com/eenchev/otel-swissknife/internal/findstore"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pii"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/pipemap"
)

// LiveMetrics is the most metrics with their attribute details in a live
// record: the cardinality explorer of Main shows the attributes of these.
const LiveMetrics = 50

// Findings are the findings of the live analysers of an analyzer, for all
// signals. Checked and Scanned are the items per signal.
type Findings struct {
	Checks      checks.Report                 `json:"checks"`
	Checked     map[model.Signal]uint64       `json:"checked"`
	PII         pii.Report                    `json:"pii"`
	Scanned     map[model.Signal]uint64       `json:"scanned"`
	Duplicates  duplicates.Report             `json:"duplicates"`
	ClockSkew   clockskew.Report              `json:"clock_skew"`
	Cardinality cardinality.Overview          `json:"cardinality"`
	Metrics     map[string]cardinality.Detail `json:"metrics"`
	// Limits are the backend limits that the checks use.
	Limits *config.Limits `json:"limits,omitempty"`
}

// LiveMap is the pipeline map of an ingestor: the flows that it receives
// their pipelines, and its destinations.
type LiveMap struct {
	Flows        pipemap.Report        `json:"flows"`
	Pipelines    []pipemap.Pipeline    `json:"pipelines"`
	Destinations []pipemap.Destination `json:"destinations"`
}

// findings are the committed findings of the partitions, or the findings
// of the analyzer records without Durable.
func (v *LiveView) findings(ctx context.Context) []*Findings {
	if v.Durable != nil {
		_, sets := v.Durable.Read(ctx, time.Now())
		out := make([]*Findings, len(sets))
		for i, d := range sets {
			out[i] = FindingsOf(d)
		}
		return v.withLive(ctx, out)
	}
	return v.liveFindings(ctx)
}

// withLive sets the detector settings in use and the number of hashes in
// memory, which only the live records have, on the committed findings fs.
func (v *LiveView) withLive(ctx context.Context, fs []*Findings) []*Findings {
	live := v.liveFindings(ctx)
	if len(live) == 0 {
		return fs
	}
	if len(fs) == 0 {
		fs = []*Findings{{}}
	}
	for _, f := range fs {
		f.Duplicates.Settings, f.ClockSkew.Settings = live[0].Duplicates.Settings, live[0].ClockSkew.Settings
		f.Duplicates.Remembered = 0
	}
	for _, l := range live {
		fs[0].Duplicates.Remembered += l.Duplicates.Remembered
	}
	return fs
}

// Snapshots is the state of the committed findings of each partition;
// nil without Durable.
func (v *LiveView) Snapshots(ctx context.Context) []findstore.Partition {
	if v.Durable == nil {
		return nil
	}
	parts, _ := v.Durable.Read(ctx, time.Now())
	return parts
}

// liveFindings are the findings of the analyzer records.
func (v *LiveView) liveFindings(ctx context.Context) []*Findings {
	lives, err := v.Get(ctx, time.Now())
	if err != nil {
		return nil
	}
	var out []*Findings
	for i := range lives {
		if lives[i].Findings != nil {
			out = append(out, lives[i].Findings)
		}
	}
	return out
}

// reportsOf is the report of each analyzer record.
func reportsOf[R any](fs []*Findings, of func(*Findings) R) []R {
	out := make([]R, len(fs))
	for i, f := range fs {
		out[i] = of(f)
	}
	return out
}

func ofSignal(sig, s model.Signal) bool { return sig == "" || s == sig }

func countOf(m map[model.Signal]uint64, sig model.Signal) uint64 {
	var n uint64
	for k, v := range m {
		if ofSignal(sig, k) {
			n += v
		}
	}
	return n
}

// keep returns the rows of list that are of sig.
func keep[R any](list []R, sig model.Signal, of func(*R) model.Signal) []R {
	out := []R{}
	for i := range list {
		if ofSignal(sig, of(&list[i])) {
			out = append(out, list[i])
		}
	}
	return out
}

// Checks is the merged check report of sig ("" is all signals).
func (v *LiveView) Checks(ctx context.Context, sig model.Signal) checks.Report {
	r := checks.Merge(reportsOf(v.findings(ctx), func(f *Findings) checks.Report {
		c := f.Checks
		c.Checked = countOf(f.Checked, sig)
		return c
	}))
	r.Issues, r.ResetAt = shown(r.Issues, sig, v.findingResets(ctx), "checks",
		func(is *checks.Issue) (model.Signal, time.Time) { return is.Signal, is.LastSeen })
	return r
}

// PII is the merged PII report of sig.
func (v *LiveView) PII(ctx context.Context, sig model.Signal) pii.Report {
	r := pii.Merge(reportsOf(v.findings(ctx), func(f *Findings) pii.Report {
		p := f.PII
		p.Scanned = countOf(f.Scanned, sig)
		return p
	}))
	r.Findings, r.ResetAt = shown(r.Findings, sig, v.findingResets(ctx), "pii",
		func(f *pii.Finding) (model.Signal, time.Time) { return f.Signal, f.LastSeen })
	return r
}

// Duplicates is the merged duplicate report of sig.
func (v *LiveView) Duplicates(ctx context.Context, sig model.Signal) duplicates.Report {
	r := duplicates.Merge(reportsOf(v.findings(ctx), func(f *Findings) duplicates.Report { return f.Duplicates }))
	r.Sources, r.ResetAt = shown(r.Sources, sig, v.findingResets(ctx), "duplicates",
		func(s *duplicates.Source) (model.Signal, time.Time) { return s.Signal, s.LastSeen })
	return r
}

// Limits are the backend limits of the first analyzer that tells them,
// and false when none does.
func (v *LiveView) Limits(ctx context.Context) (config.Limits, bool) {
	for _, f := range v.liveFindings(ctx) {
		if f.Limits != nil {
			return *f.Limits, true
		}
	}
	return config.Limits{}, false
}

// ClockSkew is the merged clock-skew report of sig.
func (v *LiveView) ClockSkew(ctx context.Context, sig model.Signal) clockskew.Report {
	r := clockskew.Merge(reportsOf(v.findings(ctx), func(f *Findings) clockskew.Report { return f.ClockSkew }))
	r.Sources, r.ResetAt = shown(r.Sources, sig, v.findingResets(ctx), "clockskew",
		func(s *clockskew.Source) (model.Signal, time.Time) { return s.Signal, s.LastSeen })
	return r
}

// Cardinality is the merged cardinality overview.
func (v *LiveView) Cardinality(ctx context.Context) cardinality.Overview {
	var o cardinality.Overview
	if v.Durable != nil {
		o = v.series(ctx).Overview()
	} else {
		o = cardinality.MergeOverviews(reportsOf(v.liveFindings(ctx), func(f *Findings) cardinality.Overview {
			return f.Cardinality
		}))
	}
	res := v.findingResets(ctx)
	o.Metrics = since(o.Metrics, res, detCardinality, func(m *cardinality.Metric) (model.Signal, time.Time) {
		return "", m.LastSeen
	})
	o.ResetAt = res.resetAt(detCardinality, "")
	return o
}

// series is the series of all partitions. The metrics of a client go to all
// partitions: a series can be in more than one.
func (v *LiveView) series(ctx context.Context) *cardinality.Tracker {
	_, sets := v.Durable.Read(ctx, time.Now())
	ts := make([]*cardinality.Tracker, len(sets))
	for i, d := range sets {
		ts[i] = d.Cardinality
	}
	if len(ts) == 1 {
		return ts[0]
	}
	v.seriesMu.Lock()
	defer v.seriesMu.Unlock()
	if v.merged == nil || !slices.Equal(ts, v.mergedOf) {
		v.merged, v.mergedOf = cardinality.MergeTrackers(ts), ts
	}
	return v.merged
}

// Metric is the merged detail of one metric; ok is false when no
// partition (or, without Durable, no analyzer record) has its detail. An
// analyzer record has only the LiveMetrics metrics with the most series.
func (v *LiveView) Metric(ctx context.Context, name string) (cardinality.Detail, bool) {
	if v.Durable != nil {
		return v.series(ctx).Detail(name)
	}
	var ds []cardinality.Detail
	for _, f := range v.liveFindings(ctx) {
		if d, ok := f.Metrics[name]; ok {
			ds = append(ds, d)
		}
	}
	return cardinality.MergeDetails(ds)
}

// Map is the merged pipeline map of sig, from the ingestor records.
func (v *LiveView) Map(ctx context.Context, sig model.Signal) LiveMap {
	lives, _ := v.Get(ctx, time.Now())
	var rs []pipemap.Report
	var ps [][]pipemap.Pipeline
	var ds [][]pipemap.Destination
	for i := range lives {
		if m := lives[i].Map; m != nil {
			rs = append(rs, m.Flows)
			ps = append(ps, m.Pipelines)
			ds = append(ds, m.Destinations)
		}
	}
	r := pipemap.Merge(rs)
	res := v.findingResets(ctx)
	r.Flows, r.ResetAt = shown(r.Flows, sig, res, resetMap,
		func(f *pipemap.Flow) (model.Signal, time.Time) { return f.Signal, f.LastSeen })
	pls := keep(pipemap.MergePipelines(ps), sig, func(p *pipemap.Pipeline) model.Signal { return p.Signal })
	hideSteps(pls, res)
	return LiveMap{Flows: r, Pipelines: pls, Destinations: pipemap.MergeDestinations(ds)}
}

// hideSteps sets the counts of the steps from before the reset of the map
// to 0, as Main hides the flows from before it. The steps stay: they are
// the config.
func hideSteps(pls []pipemap.Pipeline, res Resets) {
	for _, p := range pls {
		e, ok := res.findingsEpoch(resetMap, p.Signal)
		for i := range p.Steps {
			if s := &p.Steps[i]; ok && s.LastSeen.Before(e.Time) {
				s.Kept, s.Dropped = 0, 0
			}
		}
	}
}

// MapDestinations are the destinations on the map: their names and
// counters, never their endpoints or headers.
func MapDestinations(list []forwarder.Status) []pipemap.Destination {
	out := make([]pipemap.Destination, 0, len(list))
	for _, d := range list {
		out = append(out, pipemap.Destination{
			Name: d.Config.Name, Protocol: d.Config.Protocol, Signals: d.Config.Signals,
			Disabled: bool(d.Config.Disabled), Health: d.Health, SentItems: d.SentItems,
			FailedItems: d.FailedItems, Dropped: d.DroppedReqs, Steps: destSteps(d.Config),
		})
	}
	return out
}

// destSteps are the steps that a destination adds, in the order in which
// it does them.
func destSteps(c config.Destination) []string {
	var out []string
	if c.Batch.Active() {
		out = append(out, "batching")
	}
	if c.Faults.Active() {
		out = append(out, "fault_injection")
	}
	if c.LoadBalance != nil {
		out = append(out, "load_balancing")
	}
	return out
}

// IngestorLive is the live record of an ingestor: the stats, the newest
// requests and the pipeline map of p.
func IngestorLive(p *pipeline.Pipeline, now time.Time) *Live {
	l := &Live{Updated: now.UTC(), Signals: map[model.Signal]LiveSignal{}}
	for _, sig := range model.AllSignals {
		st := p.Stats.Get(sig)
		reqs := p.Requests[sig].Recent(LiveRequests)
		views := make([]flow.RequestView, len(reqs))
		for i, r := range reqs {
			views[i] = r.View()
		}
		l.Signals[sig] = LiveSignal{Detail: st.Detail(20), Attributes: st.Attributes(), Requests: views}
	}
	l.Map = &LiveMap{
		Flows: p.Map.Report("", now), Pipelines: p.Steps(""), Destinations: MapDestinations(p.Forward.List()),
	}
	if r := arrow.ReportOf(""); !r.Empty() {
		l.Arrow = &r
	}
	return l
}

// AnalyzerLive is the live record of an analyzer: the findings of p,
// merged over its detector sets (one for each partition).
func AnalyzerLive(p *pipeline.Pipeline, now time.Time) *Live {
	sets := p.AllDetectors()
	fs := make([]*Findings, len(sets))
	for i, d := range sets {
		fs[i] = FindingsOf(d)
	}
	f := MergeFindings(fs)
	f.Limits = new(p.Limits())
	return &Live{Updated: now.UTC(), Findings: f, Captures: p.Captures.Traffic(), Totals: p.Totals()}
}

// OnlyLive are the parts of f that the committed findings do not have: the
// settings of the detectors and the number of hashes in memory.
func (f *Findings) OnlyLive() *Findings {
	return &Findings{
		Limits: f.Limits,
		Duplicates: duplicates.Report{
			Settings: f.Duplicates.Settings, Remembered: f.Duplicates.Remembered,
		},
		ClockSkew: clockskew.Report{Settings: f.ClockSkew.Settings},
	}
}

// FindingsOf are the findings of one detector set.
func FindingsOf(d *pipeline.Detectors) *Findings {
	f := &Findings{
		Checks: d.Checks.Report(""), PII: d.PII.Report(""), Duplicates: d.Dups.Report(""),
		ClockSkew: d.Clock.Report(""), Cardinality: d.Cardinality.Overview(),
		Checked: map[model.Signal]uint64{}, Scanned: map[model.Signal]uint64{}, Metrics: map[string]cardinality.Detail{},
	}
	for _, sig := range model.AllSignals {
		f.Checked[sig] = d.Checks.Report(sig).Checked
		f.Scanned[sig] = d.PII.Report(sig).Scanned
	}
	for _, m := range f.Cardinality.Metrics[:min(len(f.Cardinality.Metrics), LiveMetrics)] {
		if dt, ok := d.Cardinality.Detail(m.Name); ok {
			f.Metrics[m.Name] = dt
		}
	}
	return f
}

// MergeFindings merges the findings of detector sets; Limits are the
// first ones.
func MergeFindings(fs []*Findings) *Findings {
	out := &Findings{
		Checks:     checks.Merge(reportsOf(fs, func(f *Findings) checks.Report { return f.Checks })),
		PII:        pii.Merge(reportsOf(fs, func(f *Findings) pii.Report { return f.PII })),
		Duplicates: duplicates.Merge(reportsOf(fs, func(f *Findings) duplicates.Report { return f.Duplicates })),
		ClockSkew:  clockskew.Merge(reportsOf(fs, func(f *Findings) clockskew.Report { return f.ClockSkew })),
		Cardinality: cardinality.MergeOverviews(reportsOf(fs, func(f *Findings) cardinality.Overview {
			return f.Cardinality
		})),
		Checked: map[model.Signal]uint64{}, Scanned: map[model.Signal]uint64{}, Metrics: map[string]cardinality.Detail{},
	}
	details := map[string][]cardinality.Detail{}
	for _, f := range fs {
		for sig, n := range f.Checked {
			out.Checked[sig] += n
		}
		for sig, n := range f.Scanned {
			out.Scanned[sig] += n
		}
		for name, d := range f.Metrics {
			details[name] = append(details[name], d)
		}
		if out.Limits == nil {
			out.Limits = f.Limits
		}
	}
	for _, m := range out.Cardinality.Metrics[:min(len(out.Cardinality.Metrics), LiveMetrics)] {
		if d, ok := cardinality.MergeDetails(details[m.Name]); ok {
			out.Metrics[m.Name] = d
		}
	}
	return out
}

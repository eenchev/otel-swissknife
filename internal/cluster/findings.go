package cluster

import (
	"context"
	"time"

	"github.com/eenchev/otel-swissknife/internal/cardinality"
	"github.com/eenchev/otel-swissknife/internal/checks"
	"github.com/eenchev/otel-swissknife/internal/clockskew"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/duplicates"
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
// and its destinations.
type LiveMap struct {
	Flows        pipemap.Report        `json:"flows"`
	Destinations []pipemap.Destination `json:"destinations"`
}

// findings are the findings of the analyzer records.
func (v *LiveView) findings(ctx context.Context) []*Findings {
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
	fs := v.findings(ctx)
	rs := make([]checks.Report, len(fs))
	for i, f := range fs {
		rs[i] = f.Checks
		rs[i].Checked = countOf(f.Checked, sig)
	}
	r := checks.Merge(rs)
	r.Issues = keep(r.Issues, sig, func(is *checks.Issue) model.Signal { return is.Signal })
	res := v.findingResets(ctx)
	r.Issues = since(r.Issues, res, "checks", func(is *checks.Issue) (model.Signal, time.Time) {
		return is.Signal, is.LastSeen
	})
	r.ResetAt = res.resetAt("checks", sig)
	return r
}

// PII is the merged PII report of sig.
func (v *LiveView) PII(ctx context.Context, sig model.Signal) pii.Report {
	fs := v.findings(ctx)
	rs := make([]pii.Report, len(fs))
	for i, f := range fs {
		rs[i] = f.PII
		rs[i].Scanned = countOf(f.Scanned, sig)
	}
	r := pii.Merge(rs)
	r.Findings = keep(r.Findings, sig, func(f *pii.Finding) model.Signal { return f.Signal })
	res := v.findingResets(ctx)
	r.Findings = since(r.Findings, res, "pii", func(f *pii.Finding) (model.Signal, time.Time) {
		return f.Signal, f.LastSeen
	})
	r.ResetAt = res.resetAt("pii", sig)
	return r
}

// Duplicates is the merged duplicate report of sig.
func (v *LiveView) Duplicates(ctx context.Context, sig model.Signal) duplicates.Report {
	fs := v.findings(ctx)
	rs := make([]duplicates.Report, len(fs))
	for i, f := range fs {
		rs[i] = f.Duplicates
	}
	r := duplicates.Merge(rs)
	r.Sources = keep(r.Sources, sig, func(s *duplicates.Source) model.Signal { return s.Signal })
	res := v.findingResets(ctx)
	r.Sources = since(r.Sources, res, "duplicates", func(s *duplicates.Source) (model.Signal, time.Time) {
		return s.Signal, s.LastSeen
	})
	r.ResetAt = res.resetAt("duplicates", sig)
	return r
}

// Limits are the backend limits of the first analyzer that tells them,
// and false when none does.
func (v *LiveView) Limits(ctx context.Context) (config.Limits, bool) {
	for _, f := range v.findings(ctx) {
		if f.Limits != nil {
			return *f.Limits, true
		}
	}
	return config.Limits{}, false
}

// ClockSkew is the merged clock-skew report of sig.
func (v *LiveView) ClockSkew(ctx context.Context, sig model.Signal) clockskew.Report {
	fs := v.findings(ctx)
	rs := make([]clockskew.Report, len(fs))
	for i, f := range fs {
		rs[i] = f.ClockSkew
	}
	r := clockskew.Merge(rs)
	r.Sources = keep(r.Sources, sig, func(s *clockskew.Source) model.Signal { return s.Signal })
	res := v.findingResets(ctx)
	r.Sources = since(r.Sources, res, "clockskew", func(s *clockskew.Source) (model.Signal, time.Time) {
		return s.Signal, s.LastSeen
	})
	r.ResetAt = res.resetAt("clockskew", sig)
	return r
}

// Cardinality is the merged cardinality overview.
func (v *LiveView) Cardinality(ctx context.Context) cardinality.Overview {
	fs := v.findings(ctx)
	os := make([]cardinality.Overview, len(fs))
	for i, f := range fs {
		os[i] = f.Cardinality
	}
	o := cardinality.MergeOverviews(os)
	res := v.findingResets(ctx)
	o.Metrics = since(o.Metrics, res, "cardinality", func(m *cardinality.Metric) (model.Signal, time.Time) {
		return "", m.LastSeen
	})
	o.ResetAt = res.resetAt("cardinality", "")
	return o
}

// Metric is the merged detail of one metric; ok is false when no
// analyzer has its detail (only the LiveMetrics metrics with the most
// series have one).
func (v *LiveView) Metric(ctx context.Context, name string) (cardinality.Detail, bool) {
	var ds []cardinality.Detail
	for _, f := range v.findings(ctx) {
		if d, ok := f.Metrics[name]; ok {
			ds = append(ds, d)
		}
	}
	return cardinality.MergeDetails(ds)
}

// Map is the merged pipeline map of sig, from the ingestor records.
func (v *LiveView) Map(ctx context.Context, sig model.Signal) (pipemap.Report, []pipemap.Destination) {
	lives, _ := v.Get(ctx, time.Now())
	var rs []pipemap.Report
	var ds [][]pipemap.Destination
	for i := range lives {
		if m := lives[i].Map; m != nil {
			rs = append(rs, m.Flows)
			ds = append(ds, m.Destinations)
		}
	}
	r := pipemap.Merge(rs)
	r.Flows = keep(r.Flows, sig, func(f *pipemap.Flow) model.Signal { return f.Signal })
	return r, pipemap.MergeDestinations(ds)
}

// MapDestinations are the destinations on the map: their names and
// counters, never their endpoints or headers.
func MapDestinations(list []forwarder.Status) []pipemap.Destination {
	out := make([]pipemap.Destination, 0, len(list))
	for _, d := range list {
		out = append(out, pipemap.Destination{
			Name: d.Config.Name, Protocol: d.Config.Protocol, Signals: d.Config.Signals,
			Disabled: d.Config.Disabled, Health: d.Health, SentItems: d.SentItems,
			FailedItems: d.FailedItems, Dropped: d.DroppedReqs,
		})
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
	l.Map = &LiveMap{Flows: p.Map.Report("", now), Destinations: MapDestinations(p.Forward.List())}
	return l
}

// AnalyzerLive is the live record of an analyzer: the findings of p.
func AnalyzerLive(p *pipeline.Pipeline, now time.Time) *Live {
	f := &Findings{
		Checks: p.Checks.Report(""), PII: p.PII.Report(""), Duplicates: p.Dups.Report(""),
		ClockSkew: p.Clock.Report(""), Cardinality: p.Cardinality.Overview(), Limits: new(p.Limits()),
		Checked: map[model.Signal]uint64{}, Scanned: map[model.Signal]uint64{}, Metrics: map[string]cardinality.Detail{},
	}
	for _, sig := range model.AllSignals {
		f.Checked[sig] = p.Checks.Report(sig).Checked
		f.Scanned[sig] = p.PII.Report(sig).Scanned
	}
	for _, m := range f.Cardinality.Metrics[:min(len(f.Cardinality.Metrics), LiveMetrics)] {
		if d, ok := p.Cardinality.Detail(m.Name); ok {
			f.Metrics[m.Name] = d
		}
	}
	return &Live{Updated: now.UTC(), Findings: f}
}

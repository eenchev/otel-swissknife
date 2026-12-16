package sampling

import (
	"fmt"
	"slices"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// Report is the result of a simulation.
type Report struct {
	Traces        int           `json:"traces"`
	Spans         int           `json:"spans"`
	SampledTraces int           `json:"sampled_traces"`
	SampledSpans  int           `json:"sampled_spans"`
	Policies      []PolicyStats `json:"policies"`
	Warnings      []string      `json:"warnings"`
	// Items lists the traces (at most the limit), in capture order.
	Items []TraceResult `json:"items"`
}

// PolicyStats counts the decisions of one top-level policy.
type PolicyStats struct {
	Name      string           `json:"name"`
	Type      string           `json:"type"`
	Decisions map[Decision]int `json:"decisions"`
}

// TraceResult is the decision for one trace.
type TraceResult struct {
	TraceID    string `json:"trace_id"`
	Service    string `json:"service"`
	Root       string `json:"root"`
	Spans      int    `json:"spans"`
	DurationMs int64  `json:"duration_ms"`
	Sampled    bool   `json:"sampled"`
	// Partial is true when the capture has no root span of the trace.
	Partial   bool       `json:"partial"`
	Decisions []Decision `json:"decisions"` // one per policy, in order
}

// Options select what the report lists.
type Options struct {
	Limit int    // traces listed; default 200
	Only  string // "", "sampled" or "not_sampled"
}

// Simulate groups the span records by trace and runs the policies on each.
func Simulate(policies []*Policy, recs []*capture.Record, opt Options) (*Report, error) {
	if opt.Limit <= 0 {
		opt.Limit = 200
	}
	order, byTrace := groupByTrace(recs)
	rep := &Report{Warnings: warnings(policies), Items: []TraceResult{}}
	for _, p := range policies {
		rep.Policies = append(rep.Policies, PolicyStats{Name: p.Name, Type: p.Type, Decisions: map[Decision]int{}})
	}
	partial := 0
	for _, id := range order {
		msg, err := capture.BuildRequest(model.Traces, byTrace[id])
		if err != nil {
			return nil, err
		}
		req, _ := msg.(*coltracepb.ExportTraceServiceRequest)
		res := rep.add(policies, NewTrace(req))
		res.TraceID = id
		if res.Partial {
			partial++
		}
		if len(rep.Items) < opt.Limit && (opt.Only == "" || (opt.Only == "sampled") == res.Sampled) {
			rep.Items = append(rep.Items, res)
		}
	}
	if partial > 0 {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf(
			"%d of %d traces have no root span in the capture: their decision can differ from the Collector's",
			partial, rep.Traces))
	}
	return rep, nil
}

// add runs the policies on one trace and counts the result.
func (rep *Report) add(policies []*Policy, t *Trace) TraceResult {
	res := TraceResult{Spans: len(t.Spans), DurationMs: t.DurationMs(), Partial: true}
	for _, s := range t.Spans {
		if len(s.Span.GetParentSpanId()) == 0 {
			res.Root, res.Partial = s.Span.GetName(), false
			res.Service = service(s)
			break
		}
	}
	if res.Partial && len(t.Spans) > 0 {
		res.Root, res.Service = t.Spans[0].Span.GetName(), service(t.Spans[0])
	}
	for i, p := range policies {
		d := p.Evaluate(t)
		res.Decisions = append(res.Decisions, d)
		rep.Policies[i].Decisions[d]++
	}
	res.Sampled = Final(res.Decisions)
	rep.Traces++
	rep.Spans += res.Spans
	if res.Sampled {
		rep.SampledTraces++
		rep.SampledSpans += res.Spans
	}
	return res
}

func service(s Span) string {
	v, _ := model.LookupAttr(s.Resource.GetAttributes(), "service.name")
	return model.AnyToString(v)
}

func groupByTrace(recs []*capture.Record) (order []string, by map[string][]*capture.Record) {
	by = map[string][]*capture.Record{}
	for _, r := range recs {
		if r.Signal != model.Traces || r.TraceID == "" {
			continue
		}
		if _, ok := by[r.TraceID]; !ok {
			order = append(order, r.TraceID)
		}
		by[r.TraceID] = append(by[r.TraceID], r)
	}
	return order, by
}

func warnings(ps []*Policy) []string {
	out := []string{}
	for _, p := range ps {
		if slices.Contains(notSimulated, p.Type) {
			out = append(out, fmt.Sprintf("policy %q (%s) is not simulated: it depends on time and rate", p.Name, p.Type))
		}
	}
	return out
}

// Package pipesim runs captured requests through a candidate pipeline
// (transforms and filters, sampling, routing, load balancing, batching and
// backend limits) without sending anything. The same capture and pipeline
// always give the same report.
package pipesim

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// Pipeline is the part of a config that decides what goes where.
type Pipeline struct {
	Processors   []config.Processor   `yaml:"processors" json:"processors"`
	Sampling     config.Sampling      `yaml:"sampling" json:"sampling"`
	Destinations []config.Destination `yaml:"destinations" json:"destinations"`
	Limits       config.Limits        `yaml:"limits" json:"limits"`
	// Resolve has the DNS answers of the load balancers: the backends of
	// each loadbalance.dns name. The simulation uses no network.
	Resolve map[string][]string `yaml:"resolve" json:"resolve"`
}

// Input is one export request, as the proxy received it.
type Input struct {
	Signal   model.Signal
	Msg      proto.Message
	Received time.Time
	// Headers are the inbound headers, lower case, with secret values
	// redacted.
	Headers map[string]string
	// Results are the live answers of the destinations, by name.
	Results map[string]flow.Result
}

// MaxItems caps the items that one run reads from a capture.
const MaxItems = 20000

// Inputs rebuilds the export requests of captured items: the items of one
// received request become one request again, in the order received.
func Inputs(recs []*capture.Record) ([]Input, error) {
	type group struct {
		first uint64
		at    time.Time
		sig   model.Signal
		recs  []*capture.Record
	}
	groups := map[string]*group{}
	for _, r := range recs {
		id := r.RequestID()
		key := fmt.Sprintf("%s/%d", r.Signal, id)
		if id == 0 {
			key = fmt.Sprintf("item/%d", r.Seq) // no request: the item alone
		}
		g, ok := groups[key]
		if !ok {
			g = &group{first: r.Seq, at: received(r), sig: r.Signal}
			groups[key] = g
		}
		g.first = min(g.first, r.Seq)
		g.recs = append(g.recs, r)
	}
	list := make([]*group, 0, len(groups))
	for _, g := range groups {
		slices.SortFunc(g.recs, func(a, b *capture.Record) int { return cmp.Compare(a.Seq, b.Seq) })
		list = append(list, g)
	}
	slices.SortFunc(list, func(a, b *group) int { return cmp.Compare(a.first, b.first) })
	out := make([]Input, 0, len(list))
	for _, g := range list {
		msg, err := capture.BuildRequest(g.sig, g.recs)
		if err != nil {
			return nil, err
		}
		first := g.recs[0]
		out = append(out, Input{
			Signal: g.sig, Msg: msg, Received: g.at, Headers: headers(first), Results: results(first),
		})
	}
	return out, nil
}

func headers(r *capture.Record) map[string]string {
	if r.Request == nil {
		return nil
	}
	return r.Request.Headers
}

func results(r *capture.Record) map[string]flow.Result {
	if r.Request == nil {
		return nil
	}
	out := map[string]flow.Result{}
	for _, d := range r.Request.Results() {
		out[d.Destination] = d.Result
	}
	return out
}

func received(r *capture.Record) time.Time {
	if r.Request != nil && !r.Request.Received.IsZero() {
		return r.Request.Received
	}
	return r.Captured
}

// Count is the size of the data at one point of the pipeline.
type Count struct {
	Requests int `json:"requests"`
	Items    int `json:"items"`
	Traces   int `json:"traces"`
}

// Reason tells why items were removed, changed, kept or routed.
type Reason struct {
	Reason string `json:"reason"`
	Items  int    `json:"items"`
}

// Stage is one step of the pipeline with what went in and out.
type Stage struct {
	Name    string   `json:"name"` // input, transforms, sampling, routing
	In      Count    `json:"in"`
	Out     Count    `json:"out"`
	Reasons []Reason `json:"reasons"`
}

// Backend is one backend of a load-balanced destination.
type Backend struct {
	Endpoint string `json:"endpoint"`
	Items    int    `json:"items"`
	Traces   int    `json:"traces"`
}

// Destination is what one destination would get. Sent.Requests counts the
// requests after batching.
type Destination struct {
	Name      string    `json:"name"`
	Primary   bool      `json:"primary"`
	Disabled  bool      `json:"disabled"`
	Signals   []string  `json:"signals"`
	Routed    Count     `json:"routed"`
	Sent      Count     `json:"sent"`
	Batching  bool      `json:"batching"`
	Backends  []Backend `json:"backends,omitempty"`
	OverLimit int       `json:"over_limit"`
	Delivery  Delivery  `json:"delivery"`
	Reasons   []Reason  `json:"reasons"`
}

// Report is the result of one run.
type Report struct {
	Stages       []Stage       `json:"stages"`
	Destinations []Destination `json:"destinations"`
	Notes        []string      `json:"notes"`
}

// Run sends the inputs through the pipeline, in memory only.
func Run(p Pipeline, in []Input) (*Report, error) {
	rep := &Report{Notes: []string{}}
	reqs := slices.Clone(in)
	rep.Stages = append(rep.Stages, Stage{Name: "input", In: count(reqs), Out: count(reqs), Reasons: []Reason{}})
	reqs, st, err := transforms(p.Processors, reqs)
	if err != nil {
		return nil, err
	}
	rep.Stages = append(rep.Stages, st)
	reqs, st, err = sample(p.Sampling, reqs)
	if err != nil {
		return nil, err
	}
	rep.Stages = append(rep.Stages, st)
	st, dests, notes, err := route(p, reqs)
	if err != nil {
		return nil, err
	}
	rep.Stages = append(rep.Stages, st)
	rep.Destinations, rep.Notes = dests, append(rep.Notes, notes...)
	return rep, nil
}

// count sizes a list of requests; traces are the distinct trace IDs of
// the spans.
func count(reqs []Input) Count {
	c := Count{Requests: len(reqs)}
	ids := map[string]bool{}
	for _, r := range reqs {
		c.Items += model.CountItems(r.Msg)
		if r.Signal == model.Traces {
			model.Walk(r.Msg, func(v *model.View) { ids[v.TraceID()] = true })
		}
	}
	c.Traces = len(ids)
	return c
}

// reasons turns counted reasons into a list, largest first, then by name.
func reasons(m map[string]int) []Reason {
	out := make([]Reason, 0, len(m))
	for r, n := range m {
		out = append(out, Reason{Reason: r, Items: n})
	}
	slices.SortFunc(out, func(a, b Reason) int {
		if c := cmp.Compare(b.Items, a.Items); c != 0 {
			return c
		}
		return cmp.Compare(a.Reason, b.Reason)
	})
	return out
}

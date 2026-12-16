// Package pipeline takes a decoded export request and hands it to the
// forwarders (first, on the hot path), then to stats and captures on a
// bounded worker pool so inspection never slows the flow down.
package pipeline

import (
	"sync"
	"sync/atomic"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cardinality"
	"github.com/eenchev/otel-swissknife/internal/checks"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// Meta describes where a request came from.
type Meta struct {
	Transport string // grpc, http/protobuf, http/json
	Peer      string
	UserAgent string
	Headers   map[string][]string // lower-case keys
	Size      int                 // payload bytes as received (after decompression)
	// NoCapture counts and forwards the request but keeps it out of
	// captures (set for requests carrying the resend marker header).
	NoCapture bool
	// SelfTelemetry marks another otel-swissknife's own logs and metrics:
	// counted only, neither forwarded nor captured, so exporting them to
	// the proxy itself cannot loop.
	SelfTelemetry bool
}

// Pipeline wires stats, captures and forwarders together.
type Pipeline struct {
	Stats    *stats.Registry
	Captures *capture.Manager
	Forward  *forwarder.Manager
	Requests map[model.Signal]*flow.Log
	// Checks has each signal's schema and semantic-convention issues.
	Checks map[model.Signal]*checks.Checker
	// Cardinality tracks the series and attribute values of every metric.
	Cardinality *cardinality.Tracker

	jobs    chan job
	dropped atomic.Uint64
	wg      sync.WaitGroup
}

type job struct {
	sig       model.Signal
	msg       proto.Message
	req       *flow.Request
	noCapture bool
}

// New creates a pipeline with `workers` inspection workers.
func New(st *stats.Registry, cm *capture.Manager, fm *forwarder.Manager, requestLog, workers int) *Pipeline {
	if workers <= 0 {
		workers = 2
	}
	p := &Pipeline{
		Stats: st, Captures: cm, Forward: fm,
		Requests: map[model.Signal]*flow.Log{}, Checks: map[model.Signal]*checks.Checker{},
		Cardinality: cardinality.New(),
		jobs:        make(chan job, 4096),
	}
	for _, s := range model.AllSignals {
		p.Requests[s] = flow.NewLog(requestLog)
		p.Checks[s] = checks.New()
	}
	for range workers {
		p.wg.Add(1)
		go p.worker()
	}
	return p
}

// InspectionDropped counts requests that were forwarded but not inspected
// because the inspection queue was full.
func (p *Pipeline) InspectionDropped() uint64 { return p.dropped.Load() }

// InspectionQueue returns the current depth and capacity of the queue.
func (p *Pipeline) InspectionQueue() (depth, capacity int) { return len(p.jobs), cap(p.jobs) }

// Handle processes one decoded request. raw is the protobuf encoding as
// received, or nil. In primary response mode the returned channel delivers
// the primary destination's answer.
func (p *Pipeline) Handle(
	sig model.Signal, msg proto.Message, raw []byte, meta Meta,
) (req *flow.Request, reply <-chan forwarder.Outcome) {
	req = flow.NewRequest(sig, meta.Transport, meta.Peer, meta.UserAgent, meta.Size, model.CountItems(msg))
	req.Headers = flow.Redact(meta.Headers)
	p.Requests[sig].Add(req)
	if meta.SelfTelemetry {
		meta.NoCapture = true
	} else {
		reply = p.Forward.Dispatch(&forwarder.Payload{
			Signal: sig, Msg: msg, Raw: raw, Headers: meta.Headers, Items: req.Items, Request: req,
		})
	}
	select {
	case p.jobs <- job{sig: sig, msg: msg, req: req, noCapture: meta.NoCapture}:
	default:
		p.dropped.Add(1)
		// Still count the request, without per-item breakdowns.
		r := p.Stats.Get(sig).Begin(meta.Transport, meta.Size)
		r.AddItems(req.Items)
		r.Done()
	}
	return req, reply
}

// Rejected counts a request that could not be decoded.
func (p *Pipeline) Rejected(sig model.Signal, transport string) {
	p.Stats.Get(sig).Rejected(transport)
}

func (p *Pipeline) worker() {
	defer p.wg.Done()
	for j := range p.jobs {
		p.inspect(j)
	}
}

func (p *Pipeline) inspect(j job) {
	rec := p.Stats.Get(j.sig).Begin(j.req.Transport, j.req.Bytes)
	chk := p.Checks[j.sig].Begin()
	card := p.Cardinality.Begin()
	fn := func(v *model.View) {
		rec.Item(v)
		chk.Item(v)
		card.Item(v)
		if !j.noCapture {
			p.Captures.Offer(v, j.req)
		}
	}
	switch m := j.msg.(type) {
	case *coltracepb.ExportTraceServiceRequest:
		model.WalkTraces(m, fn)
	case *colmetricspb.ExportMetricsServiceRequest:
		model.WalkMetrics(m, fn)
	case *collogspb.ExportLogsServiceRequest:
		model.WalkLogs(m, fn)
	}
	rec.Done()
	chk.Done()
}

// Close stops the inspection workers after draining the queue.
func (p *Pipeline) Close() {
	close(p.jobs)
	p.wg.Wait()
}

// Package pipeline takes a decoded export request and hands it to the
// forwarders (first, on the hot path), then to stats and captures on a
// bounded worker pool so inspection never slows the flow down.
package pipeline

import (
	"log/slog"
	"sync"
	"sync/atomic"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cardinality"
	"github.com/eenchev/otel-swissknife/internal/checks"
	"github.com/eenchev/otel-swissknife/internal/clockskew"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/duplicates"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pii"
	"github.com/eenchev/otel-swissknife/internal/pipemap"
	"github.com/eenchev/otel-swissknife/internal/sampling"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/transform"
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
	// PII has each signal's personal data and secret findings.
	PII map[model.Signal]*pii.Scanner
	// Cardinality tracks the series and attribute values of every metric.
	Cardinality *cardinality.Tracker
	// Clock finds services whose clocks do not agree with the proxy.
	Clock *clockskew.Tracker
	// Dups finds items that the proxy receives more than one time.
	Dups *duplicates.Detector
	// Map is the live map of the flows into the proxy.
	Map *pipemap.Map

	procs   atomic.Pointer[transform.Chain]
	sampler atomic.Pointer[sampling.Sampler]
	jobs    chan job
	// closeMu guards jobs: Handle sends under the read lock, Close closes
	// it under the write lock, thus a late request cannot panic.
	closeMu sync.RWMutex
	closed  bool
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
		PII:         map[model.Signal]*pii.Scanner{},
		Cardinality: cardinality.New(), Clock: clockskew.New(), Dups: duplicates.New(), Map: pipemap.New(),
		jobs: make(chan job, 4096),
	}
	for _, s := range model.AllSignals {
		p.Requests[s] = flow.NewLog(requestLog)
		p.Checks[s] = checks.New()
		p.PII[s] = pii.New()
	}
	_ = p.SetProcessors(nil) // an empty chain cannot fail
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
	fwdMsg, fwdRaw := msg, raw
	if !meta.SelfTelemetry {
		fwdMsg, fwdRaw = p.process(sig, msg, raw, req)
		if fwdMsg != nil {
			fwdMsg, fwdRaw = p.sample(sig, fwdMsg, fwdRaw, req)
		}
	}
	p.Requests[sig].Add(req)
	switch {
	case meta.SelfTelemetry:
		meta.NoCapture = true
	case fwdMsg != nil:
		reply = p.Forward.Dispatch(&forwarder.Payload{
			Signal: sig, Msg: fwdMsg, Raw: fwdRaw, Headers: meta.Headers, Items: model.CountItems(fwdMsg), Request: req,
		})
	}
	p.closeMu.RLock()
	defer p.closeMu.RUnlock()
	if p.closed {
		return req, reply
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

// SetProcessors compiles a new transform and filter chain and puts it in
// place for the next request. On error the current chain stays.
func (p *Pipeline) SetProcessors(cfgs []config.Processor) error {
	ch, err := transform.Compile(cfgs)
	if err != nil {
		return err
	}
	p.procs.Store(ch)
	return nil
}

// SetLimits sets the backend limits that the checks of every signal use.
func (p *Pipeline) SetLimits(l config.Limits) error {
	if err := l.Validate(); err != nil {
		return err
	}
	for _, c := range p.Checks {
		c.SetLimits(l)
	}
	return nil
}

// Limits returns the backend limits that the checks use.
func (p *Pipeline) Limits() config.Limits { return p.Checks[model.Traces].Limits() }

// Processors returns the current chain (nil before SetProcessors).
func (p *Pipeline) Processors() *transform.Chain { return p.procs.Load() }

// process runs the chain on what is forwarded; stats and captures keep
// seeing the request as received. A nil message means nothing is left.
func (p *Pipeline) process(
	sig model.Signal, msg proto.Message, raw []byte, req *flow.Request,
) (out proto.Message, outRaw []byte) {
	ch := p.procs.Load()
	if !ch.Active(sig) {
		return msg, raw
	}
	out, outRaw, err := ch.Apply(sig, msg, raw)
	if err != nil {
		slog.Warn("processors failed, forwarding the request unchanged", "signal", sig, "err", err)
		return msg, raw
	}
	n := model.CountItems(out)
	req.Forwarded = &n
	return out, outRaw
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
	chk := p.Checks[j.sig].Begin(j.req.Bytes)
	card := p.Cardinality.Begin()
	scan := p.PII[j.sig].Begin()
	dup := p.Dups.Begin(j.req.Received)
	flows := p.Map.Begin(pipemap.Request{
		Signal: j.sig, Transport: j.req.Transport, Peer: j.req.Peer, UserAgent: j.req.UserAgent, Received: j.req.Received,
	})
	fn := func(v *model.View) {
		rec.Item(v)
		chk.Item(v)
		card.Item(v)
		scan.Item(v)
		dup.Item(v)
		flows.Item(v)
		p.Clock.Observe(v, j.req.Received)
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
	scan.Done()
	dup.Done()
	flows.Done()
}

// Close stops the inspection workers after draining the queue.
func (p *Pipeline) Close() {
	p.closeMu.Lock()
	if p.closed {
		p.closeMu.Unlock()
		return
	}
	p.closed = true
	close(p.jobs)
	p.closeMu.Unlock()
	p.wg.Wait()
	if s := p.sampler.Load(); s != nil {
		s.Close() // forwards the traces that it keeps
	}
}

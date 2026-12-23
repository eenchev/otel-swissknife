// Package pipeline takes a decoded export request and hands it to the
// forwarders (first, on the hot path), then to stats and captures on a
// bounded worker pool so inspection never slows the flow down.
package pipeline

import (
	"cmp"
	"log/slog"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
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
	// NoForward inspects and captures the request only: a worker gets
	// requests that an ingestor forwarded already.
	NoForward bool
	// Source is the provenance of a request that crossed the ingestion
	// boundary; nil in the standalone role.
	Source *flow.Source
	// Received is when the ingestor received the request; zero: now.
	Received time.Time
	// Wait waits for room in the inspection queue, never drops: a worker
	// has no client to answer quickly.
	Wait bool
	// Done, when set, gets Done() after the inspection and the capture of
	// the request: the analyzer waits for it before it saves its results.
	Done *sync.WaitGroup
	// Detectors, when set, get the request in place of the detectors of
	// the pipeline: the set of the partition of an analyzer.
	Detectors *Detectors
	// NoDetect keeps the request from all detectors: the committed
	// findings of an analyzer have it already.
	NoDetect bool
}

// Pipeline wires stats, captures and forwarders together.
type Pipeline struct {
	Stats *stats.Registry
	// Captures manages the captures for the API and MCP. The ingest path
	// uses only its Sink side (field sink).
	Captures *capture.Manager
	Forward  *forwarder.Manager
	Requests map[model.Signal]*flow.Log
	// Detectors are the detectors of the requests without a set of
	// their own (Meta.Detectors).
	*Detectors
	// Map is the live map of the flows into the proxy.
	Map *pipemap.Map

	// sink takes the items for the captures: no I/O, no blocking.
	sink    capture.Sink
	procs   atomic.Pointer[transform.Chain]
	sampler atomic.Pointer[sampling.Sampler]
	// own is nil in the standalone role (see SetBoundary).
	own *own
	// deliveries is nil unless this process is an ingestor.
	deliveries *ingest.Deliveries
	jobs       chan job
	// closeMu guards jobs: Handle sends under the read lock, Close closes
	// it under the write lock, thus a late request cannot panic.
	closeMu sync.RWMutex
	closed  bool
	dropped atomic.Uint64
	// queued are the bytes of the requests in jobs, as received.
	queued atomic.Int64
	wg     sync.WaitGroup
	// setsMu guards sets, the added detector sets.
	setsMu sync.Mutex
	sets   []*Detectors
}

type job struct {
	sig       model.Signal
	msg       proto.Message
	req       *flow.Request
	noCapture bool
	done      *sync.WaitGroup
	det       *Detectors
	noDetect  bool
	self      bool // own telemetry of an otel-swissknife: not forwarded
}

// maxQueued is the most bytes in the inspection queue. A decoded request
// takes some times more memory than its bytes: a count alone does not limit
// the memory when the requests are large.
const maxQueued = 64 << 20

// room adds size to the queue, or reports that it is full. An empty queue
// has room for a request of each size.
func (p *Pipeline) room(size int64) bool {
	if n := p.queued.Add(size); n > maxQueued && n > size {
		p.queued.Add(-size)
		return false
	}
	return true
}

// New creates a pipeline with `workers` inspection workers. With 0, it
// starts one worker for each CPU (at least 2).
func New(st *stats.Registry, cm *capture.Manager, fm *forwarder.Manager, requestLog, workers int) *Pipeline {
	if workers <= 0 {
		workers = max(2, runtime.GOMAXPROCS(0))
	}
	p := &Pipeline{
		Stats: st, Captures: cm, sink: cm, Forward: fm,
		Requests: map[model.Signal]*flow.Log{}, Detectors: NewDetectors(1), Map: pipemap.New(),
		jobs: make(chan job, 4096),
	}
	for _, s := range model.AllSignals {
		p.Requests[s] = flow.NewLog(requestLog)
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
	req.Source = meta.Source
	if !meta.Received.IsZero() {
		req.Received = meta.Received
	}
	fwd := &forwarder.Payload{Signal: sig, Msg: msg, Raw: raw, Headers: meta.Headers, Items: req.Items, Request: req}
	if meta.NoForward {
		req.Await()
		fwd = nil
	} else if !meta.SelfTelemetry {
		fwd = p.process(fwd)
		if fwd != nil {
			fwd = p.sample(fwd)
		}
	}
	p.Requests[sig].Add(req)
	switch {
	case meta.SelfTelemetry:
		meta.NoCapture = true
	case fwd != nil:
		reply = p.Forward.Dispatch(fwd)
	}
	p.watch(req, meta.NoCapture)
	p.closeMu.RLock()
	defer p.closeMu.RUnlock()
	if p.closed {
		return req, reply
	}
	if meta.Done != nil {
		meta.Done.Add(1)
	}
	j := job{
		sig: sig, msg: msg, req: req, noCapture: meta.NoCapture, done: meta.Done, det: meta.Detectors,
		noDetect: meta.NoDetect, self: meta.SelfTelemetry,
	}
	size := int64(req.Bytes)
	if meta.Wait {
		p.queued.Add(size)
		p.jobs <- j
		return req, reply
	}
	sent := false
	if p.room(size) {
		select {
		case p.jobs <- j:
			sent = true
		default:
			p.queued.Add(-size)
		}
	}
	if !sent {
		if j.done != nil {
			j.done.Done()
		}
		p.dropped.Add(1)
		// Still count the request, without per-item breakdowns.
		r := p.Stats.Get(sig).Begin(meta.Transport, meta.Size)
		r.AddItems(req.Items)
		r.Done()
	}
	return req, reply
}

// watch gives the answers of the destinations of req to the analyzers.
func (p *Pipeline) watch(req *flow.Request, noCapture bool) {
	if p.deliveries != nil && req.Source != nil && !noCapture {
		p.deliveries.Watch(req)
	}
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
	for _, d := range p.lockedAll() {
		d.Checks.SetLimits(l)
	}
	p.setsMu.Unlock()
	return nil
}

// Limits returns the backend limits that the checks use.
func (p *Pipeline) Limits() config.Limits { return p.Checks.Limits() }

// Processors returns the current chain (nil before SetProcessors).
func (p *Pipeline) Processors() *transform.Chain { return p.procs.Load() }

// process runs the chain on what is forwarded; stats and captures keep
// seeing the request as received. nil means nothing is left. The result
// has only its protobuf bytes: the forwarder decodes them only for a
// destination that needs the message.
func (p *Pipeline) process(in *forwarder.Payload) *forwarder.Payload {
	ch := p.procs.Load()
	if !ch.Active(in.Signal) {
		return in
	}
	raw, counts, err := ch.ApplyRaw(in.Signal, in.Msg, in.Raw)
	if err != nil {
		slog.Warn("processors failed, forwarding the request unchanged", "signal", in.Signal, "err", err)
		return in
	}
	p.countSteps(in.Signal, ch.Steps(in.Signal), counts)
	n := counts[len(counts)-1]
	in.Request.Forwarded = &n
	if n == 0 {
		return nil
	}
	in.Msg, in.Raw, in.Items = nil, raw, n
	return in
}

// Rejected counts a request that the proxy refused, with the reason (see
// stats.RejectReasons).
func (p *Pipeline) Rejected(sig model.Signal, transport, reason string) {
	p.Stats.Get(sig).Rejected(transport, reason)
}

func (p *Pipeline) worker() {
	defer p.wg.Done()
	for j := range p.jobs {
		p.queued.Add(-int64(j.req.Bytes))
		p.inspect(j)
		if j.done != nil {
			j.done.Done()
		}
	}
}

func (p *Pipeline) inspect(j job) {
	// The statistics hold the lock of the signal until Done: the slow
	// inspectors run after it, so a large request stops no one else.
	rec := p.Stats.Get(j.sig).Begin(j.req.Transport, j.req.Bytes)
	model.Scan(j.msg, rec.Item)
	rec.Done()
	// The analyzers find the problems and capture the items of an ingestor.
	// It counts only the series, for the stats history.
	ingestor := p.own != nil
	var det *detecting
	switch {
	case ingestor:
		det = &detecting{card: p.Cardinality.Begin(), seriesOnly: true}
	case !j.noDetect:
		det = cmp.Or(j.det, p.Detectors).begin(j.req)
	}
	flows := p.Map.Begin(pipemap.Request{
		Signal: j.sig, Transport: j.req.Transport, Peer: j.req.Peer, UserAgent: j.req.UserAgent, Received: j.req.Received,
		NotForwarded: j.self,
	})
	fn := func(v *model.View) {
		det.item(v)
		flows.Item(v)
		if !j.noCapture && !ingestor {
			p.sink.Offer(v, j.req)
		}
	}
	model.Scan(j.msg, fn) // the inspectors copy what they keep
	det.done()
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

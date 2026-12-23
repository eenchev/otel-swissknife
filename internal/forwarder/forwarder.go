// Package forwarder sends received requests on to one or more destinations.
// Each destination has its own queue and workers, so a slow or dead backend
// never holds up the others. Destinations can be added, changed, switched
// on or off and removed at runtime.
package forwarder

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/numutil"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// MarkerHeader marks requests made by the composer or by resend. A
// receiver that sees it forwards the request but does not capture it.
const MarkerHeader = "x-otel-swissknife-resend"

// Payload is one received request to forward.
type Payload struct {
	Signal model.Signal
	// Msg is the request. It can be nil when Raw is set: the forwarder
	// then decodes Raw once, only for a destination that needs it.
	Msg proto.Message
	// Raw is the protobuf encoding exactly as received (nil when the
	// request came in as JSON). Sent as-is to protobuf destinations.
	Raw []byte
	// Headers are the inbound HTTP headers / gRPC metadata (lower-case keys).
	Headers map[string][]string
	Items   int
	Request *flow.Request
	// members are the payloads merged into this batch (nil when the
	// destination does not batch).
	members []*Payload
	// enc is the protobuf encoding of a payload without Raw, or the
	// decoded Raw of a payload without Msg, made once for all
	// destinations (nil outside Dispatch).
	enc *encoding
}

type encoding struct {
	once sync.Once
	b    []byte
	msg  proto.Message
	err  error
}

// protobuf returns the protobuf encoding: Raw, or Msg encoded once.
func (p *Payload) protobuf() ([]byte, error) {
	if p.Raw != nil {
		return p.Raw, nil
	}
	if p.enc == nil {
		return proto.Marshal(p.Msg)
	}
	p.enc.once.Do(func() { p.enc.b, p.enc.err = proto.Marshal(p.Msg) })
	return p.enc.b, p.enc.err
}

// message returns Msg, or Raw decoded once. A Raw that does not decode
// gives an empty request.
func (p *Payload) message() proto.Message {
	if p.Msg != nil {
		return p.Msg
	}
	decode := func() proto.Message {
		m := model.NewRequest(p.Signal)
		if err := model.Unmarshal(p.Raw, m); err != nil {
			return model.NewRequest(p.Signal)
		}
		return m
	}
	if p.enc == nil {
		return decode()
	}
	p.enc.once.Do(func() { p.enc.msg = decode() })
	return p.enc.msg
}

// setResult records res on the payload's request, or on the request of
// each payload in the batch.
func (p *Payload) setResult(dest string, res flow.Result) {
	if p.members == nil {
		p.Request.Set(dest, res)
		return
	}
	for _, m := range p.members {
		m.Request.Set(dest, res)
	}
}

// Outcome is what a destination answered.
type Outcome struct {
	Destination string
	Protocol    string
	flow.Result
	// GRPCCode / HTTPStatus carry the backend's answer so the receiver can
	// pass it straight back to the client in primary mode.
	GRPCCode     int // codes.Code, -1 if not gRPC
	HTTPStatus   int
	Body         []byte // HTTP response body as returned by the backend
	ContentType  string
	ErrorMessage string // partial success message or error text
	Retryable    bool
	RetryAfter   time.Duration
	// rest, when set, is the part of a split request that a retry sends
	// again: the other parts went through (load balancing).
	rest *Payload
}

// sender does one attempt.
type sender interface {
	send(ctx context.Context, p *Payload) Outcome
	close() error
}

type job struct {
	p     *Payload
	reply chan Outcome
}

// Destination is one running destination.
type Destination struct {
	cfg    config.Destination
	sender sender
	queue  chan *job
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	st     destStats
	// primary mirrors cfg.Primary for the workers (cfg is guarded by the
	// manager's lock).
	primary atomic.Bool
	// hists are the opt-in latency, payload and batch histograms (nil
	// when off).
	hists atomic.Pointer[destHists]
	// batcher is nil when the destination does not batch.
	batcher  *batcher
	batchLog batchLog
	// stats gets the answers and events (nil when not set).
	stats atomic.Pointer[stats.Registry]
	// down is true after a failure, until the next success.
	down atomic.Bool
}

type destStats struct {
	sentReqs, failedReqs, droppedReqs, retries atomic.Uint64
	sentItems, failedItems, rejectedItems      atomic.Uint64
	batches                                    atomic.Uint64
	bytes                                      atomic.Uint64
	inFlight                                   atomic.Int64
	latencySumUs, latencyCount                 atomic.Uint64

	mu        sync.Mutex
	lastErr   string
	lastErrAt time.Time
	lastOKAt  time.Time
	started   time.Time
}

func newSender(ctx context.Context, cfg config.Destination) (sender, error) {
	s, err := baseSender(ctx, cfg)
	if err != nil || !cfg.Faults.Active() {
		return s, err
	}
	return &faultSender{next: s, f: *cfg.Faults}, nil
}

func baseSender(ctx context.Context, cfg config.Destination) (sender, error) {
	switch {
	case cfg.Type == config.TypeBlackhole:
		return blackhole{}, nil
	case cfg.Type == config.TypeKafka:
		return newKafkaSender(cfg)
	case cfg.Type == config.TypeArrow:
		return newArrowSender(cfg)
	case cfg.LoadBalance != nil:
		return newLBSender(ctx, cfg)
	case cfg.Protocol == "grpc":
		return newGRPCSender(cfg)
	case cfg.Protocol == "http/protobuf", cfg.Protocol == "http/json":
		return newHTTPSender(cfg)
	}
	return nil, fmt.Errorf("unknown protocol %q", cfg.Protocol)
}

func newDestination(cfg config.Destination) (*Destination, error) {
	ctx, cancel := context.WithCancel(context.Background())
	s, err := newSender(ctx, cfg)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("destination %q: %w", cfg.Name, err)
	}
	d := &Destination{cfg: cfg, sender: s, queue: make(chan *job, cfg.Queue.Size), ctx: ctx, cancel: cancel}
	d.st.started = time.Now()
	d.primary.Store(cfg.Primary)
	if cfg.Batch.Active() {
		d.batcher = newBatcher(cfg, ctx.Done(), d.drop)
	}
	for range cfg.Queue.Workers {
		d.wg.Add(1)
		go d.worker()
	}
	return d, nil
}

func (d *Destination) wants(s model.Signal) bool {
	if d.cfg.Disabled {
		return false
	}
	for _, x := range d.cfg.Signals {
		if x == s {
			return true
		}
	}
	return false
}

// enqueue adds a job; when the queue is full the job is dropped.
func (d *Destination) enqueue(j *job) {
	j.p.Request.Set(d.cfg.Name, flow.Result{State: flow.StatePending})
	select {
	case d.queue <- j:
	default:
		d.drop(j, "queue full")
	}
}

func (d *Destination) drop(j *job, why string) {
	d.st.droppedReqs.Add(1)
	d.st.failedItems.Add(numutil.U64(int64(j.p.Items)))
	res := flow.Result{State: flow.StateDropped, Error: why, At: time.Now()}
	j.p.Request.Set(d.cfg.Name, res)
	d.setErr("dropped: " + why)
	if j.reply != nil {
		j.reply <- Outcome{
			Destination: d.cfg.Name, Protocol: d.cfg.Protocol, Result: res, GRPCCode: -1,
			Retryable: true, ErrorMessage: "otel-swissknife: destination " + d.cfg.Name + " " + why,
		}
	}
}

func (d *Destination) worker() {
	defer d.wg.Done()
	var batches chan []*job // nil (never ready) without batching
	if d.batcher != nil {
		batches = d.batcher.out
	}
	for {
		select {
		case <-d.ctx.Done():
			d.drainAll()
			return
		case j := <-d.queue:
			if d.ctx.Err() != nil { // stopped: send nothing new
				d.drop(j, "destination stopped")
				continue
			}
			d.handle(j)
		case b := <-batches:
			d.processBatch(b)
		}
	}
}

// handle sends a job now, or adds it to its batch and sends the batches
// that are full.
func (d *Destination) handle(j *job) {
	if d.batcher == nil {
		d.process(j)
		return
	}
	for _, b := range d.batcher.add(j) {
		d.processBatch(b)
	}
}

// drainAll drops what is left, so nobody waits forever.
func (d *Destination) drainAll() {
	if d.batcher != nil {
		for _, j := range d.batcher.drain() {
			d.drop(j, "destination stopped")
		}
	}
	for {
		select {
		case j := <-d.queue:
			d.drop(j, "destination stopped")
		default:
			return
		}
	}
}

func (d *Destination) process(j *job) {
	d.st.inFlight.Add(1)
	defer d.st.inFlight.Add(-1)
	out := d.sendWithRetry(j.p)
	d.record(j.p, out)
	j.p.Request.Set(d.cfg.Name, out.Result)
	if j.reply != nil {
		j.reply <- out
	}
}

// sendWithRetry sends p, retrying with backoff when retries are on for
// this destination and the failure is retryable.
func (d *Destination) sendWithRetry(p *Payload) Outcome {
	retry := d.cfg.Retry.On(d.primary.Load())
	start := time.Now()
	backoff := d.cfg.Retry.InitialInterval.D()
	cur := p          // what the next attempt sends
	var carried int64 // rejected items of the parts that went through
	for attempts := 1; ; attempts++ {
		out := d.sendOnce(cur, attempts)
		out.Rejected += carried
		if out.State == flow.StateOK || out.State == flow.StatePartial || !retry || !out.Retryable ||
			d.ctx.Err() != nil {
			out.rest = nil
			return out
		}
		if out.rest != nil {
			// Send only the failed part again: no duplicates for the
			// backends that took their part.
			cur, carried = out.rest, out.Rejected
			out.rest = nil
		}
		wait := max(backoff, out.RetryAfter)
		wait += time.Duration(numutil.IntN(int(wait/5) + 1)) // jitter
		if time.Since(start)+wait > d.cfg.Retry.MaxElapsedTime.D() {
			return out
		}
		d.st.retries.Add(1)
		d.setErr(out.Error + " (retrying)")
		p.setResult(d.cfg.Name, flow.Result{
			State: flow.StatePending, Error: "retrying: " + out.Error, Attempts: attempts, At: time.Now(),
		})
		select {
		case <-time.After(wait):
		case <-d.ctx.Done():
			return out
		}
		backoff = min(backoff*2, d.cfg.Retry.MaxInterval.D())
	}
}

func (d *Destination) sendOnce(p *Payload, attempt int) Outcome {
	ctx, cancel := context.WithTimeout(d.ctx, d.cfg.Timeout.D())
	defer cancel()
	t0 := time.Now()
	out := d.sender.send(ctx, p)
	lat := time.Since(t0)
	if h := d.hists.Load(); h != nil {
		h.latency.observe(lat.Seconds())
	}
	d.st.latencySumUs.Add(numutil.U64(lat.Microseconds()))
	d.st.latencyCount.Add(1)
	out.Destination, out.Protocol = d.cfg.Name, d.cfg.Protocol
	out.Attempts = attempt
	out.LatencyMs = float64(lat.Microseconds()) / 1000
	out.At = time.Now()
	return out
}

// record updates the destination's counters and status with the final
// outcome of one payload.
func (d *Destination) record(p *Payload, out Outcome) {
	d.report(p, out)
	switch out.State {
	case flow.StateOK, flow.StatePartial:
		d.st.sentReqs.Add(1)
		d.st.sentItems.Add(numutil.U64(int64(p.Items)))
		d.st.rejectedItems.Add(numutil.U64(out.Rejected))
		if out.State == flow.StatePartial {
			d.setErr("partial success: " + out.ErrorMessage)
		}
		// Rejected items keep the health at failing; a warning without
		// rejected items does not.
		if out.State == flow.StateOK || out.Rejected == 0 {
			d.st.mu.Lock()
			d.st.lastOKAt = time.Now()
			d.st.mu.Unlock()
		}
	default:
		d.st.failedReqs.Add(1)
		d.st.failedItems.Add(numutil.U64(int64(p.Items)))
		d.setErr(out.Error)
	}
	if p.Raw != nil {
		d.st.bytes.Add(uint64(len(p.Raw)))
	}
	if h := d.hists.Load(); h != nil {
		h.batch.observe(float64(p.Items))
		h.payload.observe(float64(p.size()))
	}
}

func (d *Destination) setErr(e string) {
	d.st.mu.Lock()
	defer d.st.mu.Unlock()
	d.st.lastErr = e
	d.st.lastErrAt = time.Now()
}

func (d *Destination) stop() {
	d.cancel()
	d.wg.Wait()
	if err := d.sender.close(); err != nil {
		slog.Warn("closing destination", "destination", d.cfg.Name, "err", err)
	}
}

// Status is the JSON view of a destination.
type Status struct {
	Config        config.Destination `json:"config"`
	QueueDepth    int                `json:"queue_depth"`
	QueueCapacity int                `json:"queue_capacity"`
	InFlight      int64              `json:"in_flight"`
	SentRequests  uint64             `json:"sent_requests"`
	FailedReqs    uint64             `json:"failed_requests"`
	DroppedReqs   uint64             `json:"dropped_requests"`
	Retries       uint64             `json:"retries"`
	SentItems     uint64             `json:"sent_items"`
	FailedItems   uint64             `json:"failed_items"`
	RejectedItems uint64             `json:"rejected_items"`
	// Batches is how many batches were sent (0 without batching).
	Batches      uint64     `json:"batches"`
	AvgLatencyMs float64    `json:"avg_latency_ms"`
	LastError    string     `json:"last_error,omitempty"`
	LastErrorAt  *time.Time `json:"last_error_at,omitempty"`
	LastOKAt     *time.Time `json:"last_ok_at,omitempty"`
	Health       string     `json:"health"` // ok, failing, idle, disabled
	// Backends are the current endpoints of a load-balancing destination.
	Backends []string `json:"backends,omitempty"`
	// Histograms are set when destination stats are on.
	Histograms *DestHistograms `json:"histograms,omitempty"`
	// Faults counts the injected faults (nil without fault injection).
	Faults *FaultCounts `json:"injected_faults,omitempty"`
}

func (d *Destination) status() Status {
	s := Status{
		Config:        d.cfg,
		QueueDepth:    len(d.queue),
		QueueCapacity: cap(d.queue),
		InFlight:      d.st.inFlight.Load(),
		SentRequests:  d.st.sentReqs.Load(),
		FailedReqs:    d.st.failedReqs.Load(),
		DroppedReqs:   d.st.droppedReqs.Load(),
		Retries:       d.st.retries.Load(),
		SentItems:     d.st.sentItems.Load(),
		FailedItems:   d.st.failedItems.Load(),
		RejectedItems: d.st.rejectedItems.Load(),
		Batches:       d.st.batches.Load(),
	}
	if h := d.hists.Load(); h != nil {
		s.Histograms = h.snapshot()
	}
	if n := d.st.latencyCount.Load(); n > 0 {
		s.AvgLatencyMs = float64(d.st.latencySumUs.Load()) / float64(n) / 1000
	}
	d.st.mu.Lock()
	s.LastError = d.st.lastErr
	if !d.st.lastErrAt.IsZero() {
		t := d.st.lastErrAt
		s.LastErrorAt = &t
	}
	if !d.st.lastOKAt.IsZero() {
		t := d.st.lastOKAt
		s.LastOKAt = &t
	}
	d.st.mu.Unlock()
	switch {
	case bool(d.cfg.Disabled):
		s.Health = healthDisabled
	case s.LastErrorAt != nil && (s.LastOKAt == nil || s.LastErrorAt.After(*s.LastOKAt)):
		s.Health = healthFailing
	case s.LastOKAt == nil:
		s.Health = healthIdle
	default:
		s.Health = healthOK
	}
	s.Config.Headers = redactMap(s.Config.Headers)
	s.Config.Kafka = s.Config.Kafka.Redacted()
	if lb, ok := d.sender.(interface{ Backends() []string }); ok {
		s.Backends = lb.Backends()
	}
	if fs, ok := d.sender.(*faultSender); ok {
		c := fs.counts()
		s.Faults = &c
	}
	return s
}

func redactMap(h map[string]string) map[string]string {
	if len(h) == 0 {
		return h
	}
	out := make(map[string]string, len(h))
	for k := range h {
		out[k] = "<redacted>"
	}
	return out
}

// Manager owns all destinations.
type Manager struct {
	mu    sync.RWMutex
	dests map[string]*Destination
	order []string
	mode  string // primary | async
	hists bool   // destination histograms on
	stats *stats.Registry
}

// SetHistograms turns the latency, payload and batch histograms of every
// destination on or off. Turning them on starts them empty.
func (m *Manager) SetHistograms(on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hists = on
	for _, d := range m.dests {
		d.setHists(on)
	}
}

func (d *Destination) setHists(on bool) {
	if !on {
		d.hists.Store(nil)
	} else if d.hists.Load() == nil {
		d.hists.Store(newDestHists())
	}
}

// NewManager starts the configured destinations.
func NewManager(mode string, dests []config.Destination) (*Manager, error) {
	m := &Manager{dests: map[string]*Destination{}, mode: mode}
	for _, c := range dests {
		if _, err := m.Add(c); err != nil {
			m.Close()
			return nil, err
		}
	}
	return m, nil
}

// Mode returns the response mode.
func (m *Manager) Mode() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.mode
}

// SetMode switches the response mode at runtime.
func (m *Manager) SetMode(mode string) error {
	if mode != "primary" && mode != "async" {
		return errors.New("mode must be primary or async")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mode = mode
	return nil
}

// ErrNotFound is returned for unknown destinations.
var ErrNotFound = errors.New("destination not found")

// Add starts a new destination.
func (m *Manager) Add(cfg config.Destination) (Status, error) {
	if err := cfg.Normalize(); err != nil {
		return Status{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.dests[cfg.Name]; ok {
		return Status{}, fmt.Errorf("destination %q already exists", cfg.Name)
	}
	d, err := newDestination(cfg)
	if err != nil {
		return Status{}, err
	}
	m.attachLocked(d, nil)
	if cfg.Primary {
		m.clearPrimaryLocked(cfg.Name)
	}
	m.dests[cfg.Name] = d
	m.order = append(m.order, cfg.Name)
	return d.status(), nil
}

func (m *Manager) clearPrimaryLocked(except string) {
	for name, d := range m.dests {
		if name != except && d.cfg.Primary {
			d.cfg.Primary = false
			d.primary.Store(false)
		}
	}
}

// Update replaces a destination's config (restarting it). Requests queued
// for the old one are dropped.
func (m *Manager) Update(name string, cfg config.Destination) (Status, error) {
	cfg.Name = name
	if err := cfg.Normalize(); err != nil {
		return Status{}, err
	}
	d, err := newDestination(cfg)
	if err != nil {
		return Status{}, err
	}
	m.mu.Lock()
	old, ok := m.dests[name]
	if !ok {
		m.mu.Unlock()
		d.stop()
		return Status{}, ErrNotFound
	}
	m.attachLocked(d, old)
	if cfg.Primary {
		m.clearPrimaryLocked(name)
	}
	m.dests[name] = d
	st := d.status() // under the lock: SetDisabled changes d.cfg
	m.mu.Unlock()
	go old.stop()
	return st, nil
}

// SetDisabled switches a destination off or on without losing its stats.
func (m *Manager) SetDisabled(name string, disabled bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.dests[name]
	if !ok {
		return ErrNotFound
	}
	d.cfg.Disabled = config.Disabled(disabled)
	return nil
}

// Remove stops and deletes a destination.
func (m *Manager) Remove(name string) error {
	m.mu.Lock()
	d, ok := m.dests[name]
	if ok {
		delete(m.dests, name)
		for i, x := range m.order {
			if x == name {
				m.order = append(m.order[:i], m.order[i+1:]...)
				break
			}
		}
	}
	m.mu.Unlock()
	if !ok {
		return ErrNotFound
	}
	go d.stop()
	return nil
}

// List returns the status of every destination.
func (m *Manager) List() []Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Status, 0, len(m.order))
	for _, n := range m.order {
		out = append(out, m.dests[n].status())
	}
	return out
}

// Configs returns the current destination configs (with secrets).
func (m *Manager) Configs() []config.Destination {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]config.Destination, 0, len(m.order))
	for _, n := range m.order {
		out = append(out, m.dests[n].cfg)
	}
	return out
}

// Dispatch queues the payload for every destination that wants the signal.
// In primary mode it returns a channel that receives the primary
// destination's outcome; otherwise nil.
func (m *Manager) Dispatch(p *Payload) <-chan Outcome {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var reply chan Outcome
	if (p.Raw == nil || p.Msg == nil) && p.enc == nil {
		p.enc = &encoding{}
	}
	// The primary destination gets the job first, then the others in
	// order.
	for _, primary := range []bool{true, false} {
		for _, n := range m.order {
			d := m.dests[n]
			if d.cfg.Primary != primary || !d.wants(p.Signal) {
				continue
			}
			j := &job{p: p}
			if m.mode == "primary" && primary && reply == nil {
				reply = make(chan Outcome, 1)
				j.reply = reply
			}
			d.enqueue(j)
		}
	}
	return reply
}

// Close stops all destinations.
func (m *Manager) Close() {
	m.mu.Lock()
	list := make([]*Destination, 0, len(m.dests))
	for _, d := range m.dests {
		list = append(list, d)
	}
	m.dests = map[string]*Destination{}
	m.order = nil
	m.mu.Unlock()
	for _, d := range list {
		d.stop()
	}
}

// SendOnce sends one payload to an ad-hoc destination, without queue or
// retries, and returns the backend's answer.
func SendOnce(ctx context.Context, cfg config.Destination, p *Payload) Outcome {
	c, err := NewClient(ctx, cfg)
	if err != nil {
		return Outcome{Destination: cfg.Name, GRPCCode: -1, Result: flow.Result{State: flow.StateError, Error: err.Error()}}
	}
	defer c.Close()
	return c.Send(ctx, p)
}

// Client sends payloads to one destination, without queue or retries.
// It keeps its connection between sends.
type Client struct {
	cfg config.Destination
	s   sender
}

// NewClient connects to the destination.
func NewClient(ctx context.Context, cfg config.Destination) (*Client, error) {
	if cfg.Name == "" {
		cfg.Name = "ad-hoc"
	}
	if err := cfg.Normalize(); err != nil {
		return nil, err
	}
	s, err := newSender(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &Client{cfg: cfg, s: s}, nil
}

// Send sends one payload and returns the backend's answer.
func (c *Client) Send(ctx context.Context, p *Payload) Outcome {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout.D())
	defer cancel()
	t0 := time.Now()
	out := c.s.send(ctx, p)
	out.Destination, out.Protocol = c.cfg.Name, c.cfg.Protocol
	out.Attempts = 1
	out.LatencyMs = float64(time.Since(t0).Microseconds()) / 1000
	out.At = time.Now()
	return out
}

// Close closes the connection.
func (c *Client) Close() error { return c.s.close() }

// Reorder puts the destinations in the order of names (as in the config
// file). Destinations not in names keep their order, after the others.
func (m *Manager) Reorder(names []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.order))
	seen := map[string]bool{}
	for _, n := range names {
		if _, ok := m.dests[n]; ok && !seen[n] {
			out, seen[n] = append(out, n), true
		}
	}
	for _, n := range m.order {
		if !seen[n] {
			out = append(out, n)
		}
	}
	m.order = out
}

// Batches returns the recent batches of a destination, newest first.
func (m *Manager) Batches(name string) ([]BatchRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	d, ok := m.dests[name]
	if !ok {
		return nil, ErrNotFound
	}
	return d.batchLog.recent(), nil
}

// Config returns the config of one destination.
func (m *Manager) Config(name string) (config.Destination, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	d, ok := m.dests[name]
	if !ok {
		return config.Destination{}, false
	}
	return d.cfg, true
}

// blackhole accepts everything and sends nothing.
type blackhole struct{}

func (blackhole) send(context.Context, *Payload) Outcome {
	return Outcome{GRPCCode: 0, HTTPStatus: 0, Result: flow.Result{State: flow.StateOK, Code: "OK"}}
}

func (blackhole) close() error { return nil }

// Probe sends one empty export request of sig to cfg's endpoint, without
// faults or load balancing, and returns the answer. Backends accept an
// empty request, so it checks the protocol, the path and the auth headers
// without sending data.
func Probe(ctx context.Context, cfg config.Destination, sig model.Signal) Outcome {
	cfg.Faults, cfg.LoadBalance = nil, nil
	s, err := baseSender(ctx, cfg)
	if err != nil {
		return Outcome{
			Result: flow.Result{State: flow.StateError, Error: err.Error()}, GRPCCode: -1, ErrorMessage: err.Error(),
		}
	}
	defer func() { _ = s.close() }()
	return s.send(ctx, &Payload{Signal: sig, Msg: model.NewRequest(sig)})
}

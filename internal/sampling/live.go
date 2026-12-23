package sampling

import (
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"go.yaml.in/yaml/v3"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// maxDecided is how many tail decisions are kept for late spans.
const maxDecided = 100_000

// Stats counts what the live sampler did since it started.
type Stats struct {
	HeadKeptSpans    uint64 `json:"head_kept_spans"`
	HeadDroppedSpans uint64 `json:"head_dropped_spans"`
	TailKeptTraces   uint64 `json:"tail_kept_traces"`
	TailDroppedTrace uint64 `json:"tail_dropped_traces"`
	TailKeptSpans    uint64 `json:"tail_kept_spans"`
	TailDroppedSpans uint64 `json:"tail_dropped_spans"`
	// TailBuffered is the number of traces that wait for a decision.
	TailBuffered int `json:"tail_buffered"`
}

// Add adds the counts of another sampler.
func (s *Stats) Add(o Stats) {
	s.HeadKeptSpans += o.HeadKeptSpans
	s.HeadDroppedSpans += o.HeadDroppedSpans
	s.TailKeptTraces += o.TailKeptTraces
	s.TailDroppedTrace += o.TailDroppedTrace
	s.TailKeptSpans += o.TailKeptSpans
	s.TailDroppedSpans += o.TailDroppedSpans
	s.TailBuffered += o.TailBuffered
}

// Sampler is the live head and tail sampler of the forwarded traces.
type Sampler struct {
	cfg  config.Sampling
	head func(id []byte) bool // nil when off
	tail *tailBuffer          // nil when off
	// decided gets the spans that a stage kept and dropped.
	decided Decided

	headKept, headDropped atomic.Uint64
}

// Decided gets the spans that a stage kept and dropped: the head stage
// when head is true, else the tail stage. It must not block.
type Decided func(head bool, kept, dropped int)

// NewSampler compiles the settings. emit gets the spans of the traces
// that the tail stage keeps, after the decision wait. decided can be nil.
func NewSampler(
	cfg config.Sampling, emit func(*coltracepb.ExportTraceServiceRequest), decided Decided,
) (*Sampler, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if decided == nil {
		decided = func(bool, int, int) {}
	}
	s := &Sampler{cfg: cfg, decided: decided}
	if h := cfg.Head; h != nil {
		s.head = headSampler(h.SamplingPercentage, h.HashSalt)
	}
	if t := cfg.Tail; t != nil {
		ps, err := TailPolicies(t.Policies)
		if err != nil {
			return nil, err
		}
		s.tail = newTailBuffer(ps, t.DecisionWait.D(), t.NumTraces, emit, decided)
	}
	return s, nil
}

// TailPolicies compiles the policies of the config. The forwarding path
// refuses the policies that the simulator only skips.
func TailPolicies(raw []map[string]any) ([]*Policy, error) {
	b, err := yaml.Marshal(raw)
	if err != nil {
		return nil, err
	}
	ps, err := Parse(string(b))
	if err != nil {
		return nil, fmt.Errorf("sampling.tail: %w", err)
	}
	for _, p := range ps {
		if slices.Contains(notSimulated, p.Type) {
			return nil, fmt.Errorf("sampling.tail: policy %q: type %s is not supported", p.Name, p.Type)
		}
	}
	return ps, nil
}

// headSampler keeps the same traces as the probabilistic policy.
func headSampler(pct float64, salt string) func([]byte) bool {
	ev, _ := probabilistic(&Policy{Type: "probabilistic", Probabilistic: &ProbabilisticCfg{
		SamplingPercentage: pct, HashSalt: salt,
	}})
	return func(id []byte) bool { return ev(&Trace{ID: id}) == Sampled }
}

// Config returns the settings.
func (s *Sampler) Config() config.Sampling { return s.cfg }

// Active is true when a stage is on.
func (s *Sampler) Active() bool { return s != nil && (s.head != nil || s.tail != nil) }

// Process returns the spans to forward now, or nil. The tail stage holds
// the spans of new traces and emits them later.
func (s *Sampler) Process(req *coltracepb.ExportTraceServiceRequest) *coltracepb.ExportTraceServiceRequest {
	var now []*model.View
	kept, dropped := 0, 0 // by the head stage
	model.WalkTraces(req, func(v *model.View) {
		id := v.Span().GetTraceId()
		if s.head != nil {
			if !s.head(id) {
				dropped++
				return
			}
			kept++
		}
		if s.tail == nil || s.tail.add(v) {
			now = append(now, v)
		}
	})
	if s.head != nil {
		s.headKept.Add(uint64(kept))
		s.headDropped.Add(uint64(dropped))
		s.decided(true, kept, dropped)
	}
	if len(now) == 0 {
		return nil
	}
	out, _ := model.BuildRequest(model.Traces, now).(*coltracepb.ExportTraceServiceRequest)
	return out
}

// Stats returns the counters.
func (s *Sampler) Stats() Stats {
	st := Stats{HeadKeptSpans: s.headKept.Load(), HeadDroppedSpans: s.headDropped.Load()}
	if s.tail != nil {
		s.tail.stats(&st)
	}
	return st
}

// Close decides the waiting traces now and stops the tail stage.
func (s *Sampler) Close() {
	if s.tail != nil {
		s.tail.close()
	}
}

type pending struct {
	views []*model.View
	since time.Time
}

// tailBuffer holds the spans of each trace until its decision.
type tailBuffer struct {
	policies []*Policy
	wait     time.Duration
	max      int
	emit     func(*coltracepb.ExportTraceServiceRequest)
	onDecide Decided

	mu      sync.Mutex
	traces  map[string]*pending
	order   []string        // trace IDs, oldest first
	decided map[string]bool // late spans follow the decision
	dorder  []string
	st      Stats
	closed  bool // traces are decided at once
	stop    chan struct{}
	done    chan struct{}
}

func newTailBuffer(ps []*Policy, wait time.Duration, maxTraces int,
	emit func(*coltracepb.ExportTraceServiceRequest), decided Decided,
) *tailBuffer {
	b := &tailBuffer{
		policies: ps, wait: wait, max: maxTraces, emit: emit, onDecide: decided,
		traces: map[string]*pending{}, decided: map[string]bool{},
		stop: make(chan struct{}), done: make(chan struct{}),
	}
	go b.loop(min(time.Second, max(wait/10, 10*time.Millisecond)))
	return b
}

// add holds a span. It returns true when the trace is already kept, so
// the span goes out now.
func (b *tailBuffer) add(v *model.View) (forwardNow bool) {
	id := string(v.Span().GetTraceId())
	b.mu.Lock()
	if keep, ok := b.decided[id]; ok {
		b.count(keep, 0, 1)
		b.mu.Unlock()
		return keep
	}
	p := b.traces[id]
	if p == nil {
		p = &pending{since: time.Now()}
		b.traces[id] = p
		b.order = append(b.order, id)
	}
	p.views = append(p.views, v)
	var out []*model.View
	switch {
	case b.closed: // a request that started before the close
		out = b.decide(len(b.order))
	case len(b.traces) > b.max:
		out = b.decide(1)
	}
	b.mu.Unlock()
	b.send(out)
	return false
}

func (b *tailBuffer) loop(tick time.Duration) {
	defer close(b.done)
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-b.stop:
			b.flush(true)
			return
		case <-t.C:
			b.flush(false)
		}
	}
}

// flush decides the traces that waited long enough, or all of them.
func (b *tailBuffer) flush(all bool) {
	b.mu.Lock()
	b.closed = all
	n := 0
	for n < len(b.order) && (all || time.Since(b.traces[b.order[n]].since) >= b.wait) {
		n++
	}
	out := b.decide(n)
	b.mu.Unlock()
	b.send(out)
}

// decide runs the policies on the n oldest traces and returns the spans
// to forward. Called with mu held.
func (b *tailBuffer) decide(n int) []*model.View {
	var out []*model.View
	for _, id := range b.order[:n] {
		p := b.traces[id]
		delete(b.traces, id)
		req, _ := model.BuildRequest(model.Traces, p.views).(*coltracepb.ExportTraceServiceRequest)
		t := NewTrace(req)
		ds := make([]Decision, len(b.policies))
		for i, pol := range b.policies {
			ds[i] = pol.Evaluate(t)
		}
		keep := Final(ds)
		b.remember(id, keep)
		b.count(keep, 1, len(p.views))
		if keep {
			out = append(out, p.views...)
		}
	}
	b.order = slices.Delete(b.order, 0, n)
	return out
}

func (b *tailBuffer) remember(id string, keep bool) {
	b.decided[id] = keep
	b.dorder = append(b.dorder, id)
	if len(b.dorder) > maxDecided {
		delete(b.decided, b.dorder[0])
		b.dorder = b.dorder[1:]
	}
}

func (b *tailBuffer) count(keep bool, traces, spans int) {
	t, s := uint64(traces), uint64(spans) //nolint:gosec // counts are not negative
	if keep {
		b.st.TailKeptTraces += t
		b.st.TailKeptSpans += s
		b.onDecide(false, spans, 0)
		return
	}
	b.st.TailDroppedTrace += t
	b.st.TailDroppedSpans += s
	b.onDecide(false, 0, spans)
}

// maxEmitBytes is the most span bytes of one request: the default limit
// of an OTLP/gRPC receiver is 4 MiB, and a flush can hold many traces.
const maxEmitBytes = 1 << 20

// send emits the spans, in requests of at most maxEmitBytes (or one span).
func (b *tailBuffer) send(views []*model.View) {
	for len(views) > 0 {
		n, size := 0, 0
		for n < len(views) && (n == 0 || size < maxEmitBytes) {
			size += proto.Size(views[n].Span())
			n++
		}
		req, _ := model.BuildRequest(model.Traces, views[:n]).(*coltracepb.ExportTraceServiceRequest)
		b.emit(req)
		views = views[n:]
	}
}

func (b *tailBuffer) stats(st *Stats) {
	b.mu.Lock()
	defer b.mu.Unlock()
	buffered := len(b.traces)
	*st = Stats{
		HeadKeptSpans: st.HeadKeptSpans, HeadDroppedSpans: st.HeadDroppedSpans,
		TailKeptTraces: b.st.TailKeptTraces, TailDroppedTrace: b.st.TailDroppedTrace,
		TailKeptSpans: b.st.TailKeptSpans, TailDroppedSpans: b.st.TailDroppedSpans, TailBuffered: buffered,
	}
}

func (b *tailBuffer) close() {
	close(b.stop)
	<-b.done
}

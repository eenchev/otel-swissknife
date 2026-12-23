package forwarder

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// fakeSender counts the items it gets. It fails the first fails sends,
// and it waits for gate (when set) before it answers.
type fakeSender struct {
	t       *testing.T
	mu      sync.Mutex
	items   int
	fails   int
	closed  bool
	entered chan struct{}
	gate    chan struct{}
}

func (f *fakeSender) send(_ context.Context, p *Payload) Outcome {
	if f.entered != nil {
		select {
		case f.entered <- struct{}{}:
		default:
		}
	}
	if f.gate != nil {
		<-f.gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		f.t.Error("send on a closed backend")
	}
	if f.fails > 0 {
		f.fails--
		return Outcome{GRPCCode: 14, Retryable: true, Result: flow.Result{State: flow.StateError, Error: "down"}}
	}
	model.Walk(p.Msg, func(*model.View) { f.items++ })
	return Outcome{GRPCCode: 0, Result: flow.Result{State: flow.StateOK}}
}

func (f *fakeSender) close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func (f *fakeSender) state() (items int, closed bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.items, f.closed
}

func fakeLB(routing string, fakes map[string]*fakeSender) *lbSender {
	l := &lbSender{
		cfg:      config.Destination{Name: "lb", LoadBalance: &config.LoadBalance{Routing: routing}},
		backends: map[string]*lbBackend{}, stop: make(chan struct{}),
	}
	for e, f := range fakes {
		l.backends[e] = &lbBackend{s: f}
		l.order = append(l.order, e)
	}
	sortStrings(l.order)
	return l
}

func sortStrings(s []string) {
	for i := range s {
		for j := i + 1; j < len(s); j++ {
			if s[j] < s[i] {
				s[i], s[j] = s[j], s[i]
			}
		}
	}
}

// tracesPayload has n spans, each in its own trace.
func tracesPayload(n int) *Payload {
	req := traceReq(n)
	for i, sp := range req.ResourceSpans[0].ScopeSpans[0].Spans {
		sp.TraceId[0], sp.TraceId[1] = byte(i), byte(i>>8)
	}
	return &Payload{Signal: model.Traces, Msg: req, Items: n, Request: flow.NewRequest(model.Traces, "grpc", "", "", 0, n)}
}

// A backend that DNS removes is closed only after its sends end.
func TestLBRemovedBackendWaitsForSends(t *testing.T) {
	a := &fakeSender{t: t, entered: make(chan struct{}, 1), gate: make(chan struct{})}
	b := &fakeSender{t: t}
	l := fakeLB("round_robin", map[string]*fakeSender{"a": a, "b": b})
	sent := make(chan Outcome, 1)
	go func() { sent <- l.send(context.Background(), tracesPayload(1)) }() // round robin: a first
	<-a.entered
	removed := make(chan error, 1)
	go func() { removed <- l.setEndpoints([]string{"b"}) }()
	for !slices.Equal(l.Backends(), []string{"b"}) { // the new set is live during the send
		time.Sleep(time.Millisecond)
	}
	select {
	case <-removed:
		t.Fatal("the backend closed during a send")
	case <-time.After(50 * time.Millisecond):
	}
	close(a.gate)
	if out := <-sent; out.State != flow.StateOK {
		t.Errorf("send: %+v", out)
	}
	if err := <-removed; err != nil {
		t.Fatal(err)
	}
	if _, closed := a.state(); !closed {
		t.Error("the removed backend is open")
	}
	if err := l.close(); err != nil {
		t.Fatal(err)
	}
	if out := l.send(context.Background(), tracesPayload(1)); out.State != flow.StateError || !out.Retryable {
		t.Errorf("send after close: %+v", out)
	}
	if _, closed := b.state(); !closed {
		t.Error("close left a backend open")
	}
}

// Sends and DNS changes at the same time (go test -race).
func TestLBConcurrentChanges(t *testing.T) {
	fakes := map[string]*fakeSender{"a": {t: t}, "b": {t: t}, "c": {t: t}}
	l := fakeLB("trace_id", fakes)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 50 {
				l.send(context.Background(), tracesPayload(8))
			}
		})
	}
	sets := [][]string{{"a", "b"}, {"b", "c"}, {"a", "b", "c"}}
	for i := range 30 {
		// Only known backends: no new senders are made.
		l.mu.Lock()
		for _, e := range []string{"a", "b", "c"} {
			if _, ok := l.backends[e]; !ok {
				f := &fakeSender{t: t}
				l.backends[e] = &lbBackend{s: f}
			}
		}
		l.mu.Unlock()
		if err := l.setEndpoints(sets[i%len(sets)]); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	_ = l.close()
}

// A retry of a split request sends only the part of the backend that
// failed. The backend that took its part does not get it again.
func TestLBRetryNoDuplicates(t *testing.T) {
	a, b := &fakeSender{t: t}, &fakeSender{t: t, fails: 2}
	l := fakeLB("trace_id", map[string]*fakeSender{"a": a, "b": b})
	on := true
	d := &Destination{cfg: config.Destination{
		Name: "lb", Timeout: config.Duration(time.Second),
		Retry: config.Retry{
			Enabled: &on, InitialInterval: config.Duration(time.Millisecond), MaxInterval: config.Duration(time.Millisecond),
			MaxElapsedTime: config.Duration(5 * time.Second),
		},
	}, sender: l}
	d.ctx, d.cancel = context.WithCancel(context.Background())
	defer d.cancel()
	p := tracesPayload(40)
	out := d.sendWithRetry(p)
	if out.State != flow.StateOK || out.Attempts != 3 {
		t.Fatalf("outcome: %+v", out)
	}
	na, _ := a.state()
	nb, _ := b.state()
	if na == 0 || nb == 0 || na+nb != 40 {
		t.Errorf("items: a %d, b %d; want each item once, 40 in all", na, nb)
	}
}

// A request whose parts all fail is sent again in full.
func TestLBRestNilWhenNothingWentThrough(t *testing.T) {
	outs := []backendOutcome{
		{"a", Outcome{Retryable: true, Result: flow.Result{State: flow.StateError}}},
		{"b", Outcome{Result: flow.Result{State: flow.StateOK}}},
	}
	groups := map[string][]*model.View{}
	model.Walk(traceReq(2), func(v *model.View) { groups["a"] = append(groups["a"], v) })
	if r := rest(tracesPayload(2), outs, groups); r == nil || r.Items != 2 {
		t.Errorf("rest: %+v", r)
	}
	outs[1].out.State = flow.StateError
	outs[1].out.Retryable = true
	if r := rest(tracesPayload(2), outs, groups); r != nil {
		t.Error("rest when nothing went through")
	}
	outs[1].out.State, outs[0].out.Retryable = flow.StateOK, false
	if r := rest(tracesPayload(2), outs, groups); r != nil {
		t.Error("rest for a failure that is not retryable")
	}
}

// Keys that differ only at the end spread over all backends.
func TestPickSpreadsSimilarKeys(t *testing.T) {
	for _, n := range []int{2, 3, 5} {
		for port := range 50 {
			var order []string
			for i := range n {
				order = append(order, fmt.Sprintf("10.0.0.%d:%d", i+1, 4317+port))
			}
			got := map[string]int{}
			const keys = 1000
			for i := range keys {
				got[pick(order, fmt.Sprintf("service-%d", i))]++
			}
			for _, e := range order {
				if want := keys / n; got[e] < want*7/10 || got[e] > want*13/10 {
					t.Errorf("%d backends: %s has %d of %d keys", n, e, got[e], keys)
				}
			}
		}
	}
}

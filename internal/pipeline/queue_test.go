package pipeline

import (
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// stuckSink holds the inspection at the first item until open closes.
type stuckSink struct{ in, open chan struct{} }

func (s stuckSink) Offer(*model.View, *flow.Request) {
	select {
	case s.in <- struct{}{}:
	default:
	}
	<-s.open
}

// While one large request is inspected, the statistics answer, and the
// queue keeps a limited number of bytes, not only of requests.
func TestSlowInspection(t *testing.T) {
	fm, err := forwarder.NewManager("async", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer fm.Close()
	p := New(stats.NewRegistry(), capture.NewManager(10, ""), fm, 10, 1)
	sink := stuckSink{in: make(chan struct{}, 1), open: make(chan struct{})}
	p.sink = sink
	send := func(size int) {
		p.Handle(model.Traces, testutil.Traces("shop", testutil.Span(1, 1, 0, "a", 0, 1, false)), nil, Meta{Size: size})
	}
	send(maxQueued * 2) // larger than the limit: an empty queue takes it
	<-sink.in
	read := make(chan uint64, 1)
	go func() { read <- p.Stats.Get(model.Traces).Summary().Items }()
	select {
	case n := <-read:
		if n != 1 {
			t.Errorf("%d items", n)
		}
	case <-time.After(5 * time.Second):
		t.Error("the inspection blocks the statistics")
	}
	for range 3 {
		send(maxQueued / 2)
	}
	if n := p.InspectionDropped(); n != 1 {
		t.Errorf("%d requests dropped, want 1: two fill the queue", n)
	}
	close(sink.open)
	p.Close()
	if n := p.queued.Load(); n != 0 {
		t.Errorf("%d bytes in the empty queue", n)
	}
	if n := p.Stats.Get(model.Traces).Summary().Items; n != 4 {
		t.Errorf("%d items in the statistics: a dropped request counts too", n)
	}
}

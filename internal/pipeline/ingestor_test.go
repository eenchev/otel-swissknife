package pipeline

import (
	"sync/atomic"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

type countSink struct{ n atomic.Int64 }

func (s *countSink) Offer(*model.View, *flow.Request) { s.n.Add(1) }

// The analyzers find the problems and capture the items of an ingestor:
// the ingestor itself keeps only the statistics, the map and the series.
func TestIngestorInspection(t *testing.T) {
	for _, ingestor := range []bool{false, true} {
		fm, err := forwarder.NewManager("async", nil)
		if err != nil {
			t.Fatal(err)
		}
		p := New(stats.NewRegistry(), capture.NewManager(10, ""), fm, 10, 1)
		sink := &countSink{}
		p.sink = sink
		if ingestor {
			p.SetBoundary(ingest.NewBoundary(nil, false, 0), 1)
		}
		for range 2 { // the second one is a duplicate
			p.Handle(model.Metrics, testutil.Gauge("shop", "up", 3), nil, Meta{Peer: "10.0.0.1"})
		}
		p.Close()
		fm.Close()
		if n := p.Stats.Get(model.Metrics).Summary().Items; n != 6 {
			t.Errorf("ingestor %v: %d items", ingestor, n)
		}
		if ms := p.Cardinality.Overview().Metrics; len(ms) != 1 {
			t.Errorf("ingestor %v: metrics %v", ingestor, ms)
		}
		items, dups := sink.n.Load(), p.Totals()[model.Metrics].Duplicates
		if ingestor && (items != 0 || dups != 0) || !ingestor && (items != 6 || dups == 0) {
			t.Errorf("ingestor %v: %d items to the captures, %d duplicates", ingestor, items, dups)
		}
	}
}

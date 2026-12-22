package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/analyzer"
	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/findstore"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/receiver"
)

// pipeHandler is the handler of the analyzer role: the pipeline captures,
// the capture manager saves, the detector set of the partition (sets,
// when not nil) finds.
type pipeHandler struct {
	p    *pipeline.Pipeline
	sets *findstore.Store
}

func (h pipeHandler) Handle(ev *ingest.Event, w analyzer.Work) error {
	return h.p.HandleEvent(ev, pipeline.EventOptions{
		Detectors: h.sets.Detectors(w.Partition), NoDetect: !w.Detect, Done: w.Done,
	})
}

func (h pipeHandler) Deliver(ds []flow.Delivery, seen func(string) bool) {
	h.p.Captures.Deliver(ds, seen)
}

func (h pipeHandler) Sync() error { return h.p.Captures.Save() }

// An ingestor writes, an analyzer processes the archive: the items are in
// the analyzer's capture with the ingestor as source, and the checkpoints
// count each event once.
func TestAnalyzerProcessesArchive(t *testing.T) {
	sh := newShared(t)
	in := startIngestor(t, sh)
	rd := startReader(t, sh) // only for its pipeline
	an := analyzer.New(sh.ar, archive.Instance{ID: "work-b", Boot: "boot-9"}, pipeHandler{p: rd.p},
		analyzer.Config{Poll: 10 * time.Millisecond, CommitEvery: 10 * time.Millisecond})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { an.Run(ctx); close(done) }()
	for range 3 {
		if _, err := exportTraces(t, in.addr[receiver.GRPC], sampleTraces()); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "3 events handled and checkpointed", func() bool {
		return an.Stats.Events.Load() == 3 && checkpointEvents(t, sh.ar) == 3
	})
	items := tailOf(t, rd.p.Captures, model.Traces).Find(capture.Query{Limit: 100}).Items
	if len(items) != 6 {
		t.Fatalf("%d captured spans, want 6", len(items))
	}
	for _, x := range items {
		if x.Request.Source == nil || x.Request.Source.Ingestor != "ing-a" {
			t.Fatalf("source %+v", x.Request.Source)
		}
	}
	cancel()
	<-done
	if an.Stats.Leases.Load() != 0 {
		t.Error("the analyzer kept its leases after it stopped")
	}
}

func checkpointEvents(t *testing.T, ar *archive.Archive) uint64 {
	t.Helper()
	var n uint64
	for p := range ar.Partitions() {
		streams, err := ar.Streams(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range streams {
			cp, err := ar.Checkpoint(t.Context(), p, s)
			if err != nil {
				t.Fatal(err)
			}
			n += cp.Events
		}
	}
	return n
}

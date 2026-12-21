package e2e

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/analyzer"
	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/storage"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// allSpans is the capture of the multi-instance tests: every span, kept
// in the shared capture store.
var allSpans = capture.Definition{ID: "all", Name: "all", Signal: model.Traces, Persist: true, Version: 1}

// anNode is one analyzer process: its own archive client (with its own
// faults), pipeline, capture manager and capture store partition.
type anNode struct {
	id   string
	st   *objstoretest.Faulty
	an   *analyzer.Analyzer
	caps *capture.Manager
	stop context.CancelFunc
	done chan struct{}
}

func startAnalyzerNode(t *testing.T, sh *shared, capDir, id string, cfg analyzer.Config) *anNode {
	t.Helper()
	st := &objstoretest.Faulty{Store: sh.st} // the faults of sh, then its own
	ar, err := archive.Open(t.Context(), st, storage.DefaultTenant, sh.ar.Partitions())
	if err != nil {
		t.Fatal(err)
	}
	fwd, err := forwarder.NewManager("async", nil)
	if err != nil {
		t.Fatal(err)
	}
	caps := capture.NewManager(10_000, "")
	caps.SetStore(storage.NewFile(capDir, storage.Identity{
		Tenant: storage.DefaultTenant, Part: storage.Part{Ingestor: id, Boot: "boot-1"},
	}))
	if _, err := caps.Sync([]capture.Definition{allSpans}); err != nil {
		t.Fatal(err)
	}
	p := pipeline.New(stats.NewRegistry(), caps, fwd, 100, 1)
	n := &anNode{id: id, st: st, caps: caps, done: make(chan struct{})}
	n.an = analyzer.New(ar, archive.Instance{ID: id, Boot: "boot-1"}, pipeHandler{p}, cfg)
	ctx, cancel := context.WithCancel(context.Background())
	n.stop = cancel
	go func() { n.an.Run(ctx); close(n.done) }()
	t.Cleanup(func() {
		n.halt()
		p.Close()
		fwd.Close()
	})
	return n
}

func (n *anNode) halt() {
	n.stop()
	<-n.done
}

// spansIn reads the shared capture store as Main does: the items of all
// analyzers, by span name.
func spansIn(t *testing.T, capDir string) map[string]int {
	t.Helper()
	main := capture.NewManager(100_000, "")
	main.SetStore(storage.NewFile(capDir, storage.Identity{
		Tenant: storage.DefaultTenant, Part: storage.Part{Ingestor: "main", Boot: "boot-1"},
	}))
	if _, err := main.Sync([]capture.Definition{allSpans}); err != nil {
		t.Fatal(err)
	}
	if err := main.Refresh(); err != nil && !errors.Is(err, storage.ErrNotFound) {
		t.Fatal(err)
	}
	s, _ := main.Session(allSpans.ID)
	out := map[string]int{}
	for _, r := range s.Records() {
		out[r.Name]++
	}
	return out
}

// sendSpans exports n requests of one uniquely named span to addr, from
// conc goroutines.
func sendSpans(t *testing.T, addr, prefix string, n int) {
	t.Helper()
	var wg sync.WaitGroup
	var failed atomic.Int32
	for i := range n {
		wg.Go(func() {
			name := fmt.Sprintf("%s-%03d", prefix, i)
			req := testutil.Traces("svc-"+prefix, testutil.Span(byte(i%250+1), byte(i%250+1), 0, name, 0, 1, false))
			if _, err := exportTraces(t, addr, req); err != nil {
				failed.Add(1)
			}
		})
	}
	wg.Wait()
	if failed.Load() > 0 {
		t.Fatalf("%d of %d exports from %s failed", failed.Load(), n, prefix)
	}
}

func fastAnalyzer(maxParts int) analyzer.Config {
	return analyzer.Config{
		LeaseTTL: 600 * time.Millisecond, Poll: 10 * time.Millisecond, CommitEvery: 20 * time.Millisecond,
		MaxPartitions: maxParts,
	}
}

func checkOnce(t *testing.T, got map[string]int, prefixes []string, n int) {
	t.Helper()
	for _, p := range prefixes {
		for i := range n {
			name := fmt.Sprintf("%s-%03d", p, i)
			if got[name] < 1 {
				t.Errorf("span %s is lost", name)
			}
		}
	}
}

// Three ingestors write, two analyzers share the four partitions: each
// event is checkpointed once, and Main sees each span once.
func TestManyIngestorsManyAnalyzers(t *testing.T) {
	sh := newShared(t)
	capDir := t.TempDir()
	ids := []string{"ing-0", "ing-1", "ing-2"}
	addrs := make([]string, 0, len(ids))
	for _, id := range ids {
		addrs = append(addrs, startIngestorAs(t, sh, id, nil).addr[receiver.GRPC])
	}
	a := startAnalyzerNode(t, sh, capDir, "an-a", fastAnalyzer(2))
	b := startAnalyzerNode(t, sh, capDir, "an-b", fastAnalyzer(2))
	const per = 40
	var wg sync.WaitGroup
	for i, addr := range addrs {
		wg.Go(func() { sendSpans(t, addr, ids[i], per) })
	}
	wg.Wait()
	total := uint64(per * len(ids))
	eventuallyWithin(t, 15*time.Second, "all events checkpointed", func() bool {
		return checkpointEvents(t, sh.ar) == total
	})
	if a.an.Stats.Leases.Load() != 2 || b.an.Stats.Leases.Load() != 2 {
		t.Errorf("leases a %d, b %d, want 2 each", a.an.Stats.Leases.Load(), b.an.Stats.Leases.Load())
	}
	if got := a.an.Stats.Events.Load() + b.an.Stats.Events.Load(); got != total {
		t.Errorf("handled %d events, want %d (no failure, so no event twice)", got, total)
	}
	got := spansIn(t, capDir)
	checkOnce(t, got, ids, per)
	for name, n := range got {
		if n != 1 {
			t.Errorf("span %s %d times in Main", name, n)
		}
	}
}

// An analyzer loses the storage in the middle of the work (a network
// split: it cannot renew or release its leases). The other analyzer takes
// the partitions when the leases expire. No event is lost; an event can
// come two times (at least once).
func TestAnalyzerSplitTakeOver(t *testing.T) {
	sh := newShared(t)
	capDir := t.TempDir()
	in := startIngestorAs(t, sh, "ing-0", nil)
	a := startAnalyzerNode(t, sh, capDir, "an-a", fastAnalyzer(0))
	sendSpans(t, in.addr[receiver.GRPC], "before", 30)
	eventuallyWithin(t, 10*time.Second, "an-a checkpointed", func() bool { return checkpointEvents(t, sh.ar) == 30 })
	b := startAnalyzerNode(t, sh, capDir, "an-b", fastAnalyzer(0))
	if b.an.Stats.Leases.Load() != 0 {
		t.Fatalf("an-b took %d leases from a live holder", b.an.Stats.Leases.Load())
	}
	a.st.SetFail(func(string, string) error { return errors.New("network split") })
	sendSpans(t, in.addr[receiver.GRPC], "after", 30)
	eventuallyWithin(t, 15*time.Second, "an-b took over and checkpointed", func() bool {
		return checkpointEvents(t, sh.ar) == 60 && b.an.Stats.Leases.Load() == int64(sh.ar.Partitions())
	})
	if a.an.Stats.LeasesLost.Load() == 0 && a.an.Stats.Errors.Load() == 0 {
		t.Error("an-a saw no error and no lost lease during the split")
	}
	a.halt()
	checkOnce(t, spansIn(t, capDir), []string{"before", "after"}, 30)
}

// Two analyzers share the partitions (max_partitions: 2 of 4). One
// crashes (a network split, its leases stay until they expire, its status
// goes stale). The other takes all partitions, although its share is 2,
// and no event waits for ever.
func TestCrashedShareIsTakenOver(t *testing.T) {
	sh := newShared(t)
	capDir := t.TempDir()
	in := startIngestorAs(t, sh, "ing-0", nil)
	var live atomic.Int64
	live.Store(2)
	cfg := fastAnalyzer(2)
	cfg.Peers = func(context.Context) (int, error) { return int(live.Load()), nil }
	a := startAnalyzerNode(t, sh, capDir, "an-a", cfg)
	b := startAnalyzerNode(t, sh, capDir, "an-b", cfg)
	sendSpans(t, in.addr[receiver.GRPC], "before", 30)
	eventuallyWithin(t, 10*time.Second, "shared and checkpointed", func() bool {
		return checkpointEvents(t, sh.ar) == 30 && a.an.Stats.Leases.Load() == 2 && b.an.Stats.Leases.Load() == 2
	})
	a.st.SetFail(func(string, string) error { return errors.New("crashed") })
	live.Store(1)
	sendSpans(t, in.addr[receiver.GRPC], "after", 30)
	eventuallyWithin(t, 15*time.Second, "an-b took the share of an-a", func() bool {
		return checkpointEvents(t, sh.ar) == 60 && b.an.Stats.Leases.Load() == int64(sh.ar.Partitions())
	})
	a.halt()
	checkOnce(t, spansIn(t, capDir), []string{"before", "after"}, 30)
}

// The storage is slow (S3 latency spikes): the ingestors still accept,
// the analyzers still keep up, and nothing is lost.
func TestSlowSharedStorage(t *testing.T) {
	sh := newShared(t)
	sh.st.SetDelay(30 * time.Millisecond)
	capDir := t.TempDir()
	in := startIngestorAs(t, sh, "ing-0", nil)
	// The lease TTL must be much longer than the storage latency
	// (docs/analyzer.md): with 600 ms, a slow CI machine renews too late,
	// and the leases move between the analyzers all the time.
	cfg := fastAnalyzer(2)
	cfg.LeaseTTL = 5 * time.Second
	startAnalyzerNode(t, sh, capDir, "an-a", cfg)
	startAnalyzerNode(t, sh, capDir, "an-b", cfg)
	sendSpans(t, in.addr[receiver.GRPC], "slow", 40)
	// The race detector makes each step slower: give it more time.
	wait := 20 * time.Second
	if raceOn {
		wait *= 3
	}
	eventuallyWithin(t, wait, "all events checkpointed", func() bool {
		return checkpointEvents(t, sh.ar) == 40
	})
	checkOnce(t, spansIn(t, capDir), []string{"slow"}, 40)
}

// The storage fails writes: first one manifest write in five (the
// writer retries them), then all of them for a while (the clients get
// errors). An accepted request is never lost.
func TestFlakyStorageNeverLosesAccepted(t *testing.T) {
	sh := newShared(t)
	var n atomic.Int64
	var down atomic.Bool
	sh.st.SetFail(func(op, key string) error {
		if (op != "put" && op != "create") || !strings.Contains(key, "/man/") {
			return nil
		}
		if down.Load() || n.Add(1)%5 == 0 {
			return errors.New("injected manifest failure")
		}
		return nil
	})
	capDir := t.TempDir()
	in := startIngestorAs(t, sh, "ing-0", nil)
	startAnalyzerNode(t, sh, capDir, "an-a", fastAnalyzer(0))
	var accepted []string
	refused := 0
	for i := range 45 {
		down.Store(i >= 30 && i < 32)
		name := fmt.Sprintf("flaky-%03d", i)
		req := testutil.Traces("svc", testutil.Span(byte(i+1), byte(i+1), 0, name, 0, 1, false))
		if _, err := exportTraces(t, in.addr[receiver.GRPC], req); err != nil {
			refused++
			continue
		}
		accepted = append(accepted, name)
	}
	if refused == 0 || len(accepted) < 30 {
		t.Fatalf("%d accepted, %d refused: the retries must hide the single failures, the outage must refuse",
			len(accepted), refused)
	}
	sh.st.SetFail(nil)
	eventuallyWithin(t, 15*time.Second, "the accepted spans in Main", func() bool {
		got := spansIn(t, capDir)
		for _, name := range accepted {
			if got[name] == 0 {
				return false
			}
		}
		return true
	})
}

// A load test of the distributed path: 2 ingestors and 2 analyzers, 600
// requests from 12 clients. Each request is committed before its answer,
// and all are checkpointed. It logs the rate.
func TestDistributedLoad(t *testing.T) {
	if testing.Short() || raceOn {
		t.Skip("load test: not with -short or -race")
	}
	sh := newShared(t)
	capDir := t.TempDir()
	ins := []string{
		startIngestorAs(t, sh, "ing-0", nil).addr[receiver.GRPC],
		startIngestorAs(t, sh, "ing-1", nil).addr[receiver.GRPC],
	}
	startAnalyzerNode(t, sh, capDir, "an-a", fastAnalyzer(2))
	startAnalyzerNode(t, sh, capDir, "an-b", fastAnalyzer(2))
	const clients, per = 12, 50
	start := time.Now()
	var wg sync.WaitGroup
	for c := range clients {
		wg.Go(func() { sendSpans(t, ins[c%2], fmt.Sprintf("load%02d", c), per) })
	}
	wg.Wait()
	accepted := time.Since(start)
	eventuallyWithin(t, 30*time.Second, "all events checkpointed", func() bool {
		return checkpointEvents(t, sh.ar) == clients*per
	})
	t.Logf("%d requests: accepted in %v (%.0f/s), checkpointed in %v", clients*per, accepted,
		float64(clients*per)/accepted.Seconds(), time.Since(start))
}

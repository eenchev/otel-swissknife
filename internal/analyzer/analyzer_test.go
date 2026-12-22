package analyzer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
)

var (
	ingA = archive.Instance{ID: "ing-a"}
	ingB = archive.Instance{ID: "ing-b", Boot: "boot-1"}
	anaX = archive.Instance{ID: "ana-x", Boot: "boot-1"}
	anaY = archive.Instance{ID: "ana-y", Boot: "boot-1"}
)

// handler records the events. failSync makes Sync fail; bad marks the
// event ids that Handle refuses.
type handler struct {
	mu       sync.Mutex
	events   []*ingest.Event
	synced   int // events at the last Sync
	syncs    int
	failSync bool
	bad      map[string]bool
	detected int // events with Work.Detect
	captured int // events without Work.Captured
	// delivered are the ids of the deliveries, and early those whose event
	// was not complete or not seen.
	delivered, early []string
}

func (h *handler) Handle(ev *ingest.Event, w Work) error {
	done := w.Done
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.bad[ev.ID] {
		return errors.New("bad event")
	}
	if w.Detect {
		h.detected++
	}
	if !w.Captured {
		h.captured++
	}
	done.Add(1)
	go func() { // the results come later, as in the pipeline
		time.Sleep(time.Millisecond)
		h.mu.Lock()
		h.events = append(h.events, ev)
		h.mu.Unlock()
		done.Done()
	}()
	return nil
}

func (h *handler) Deliver(ds []flow.Delivery, seen func(string) bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, d := range ds {
		h.delivered = append(h.delivered, d.EventID)
		done := slices.ContainsFunc(h.events, func(ev *ingest.Event) bool { return ev.ID == d.EventID })
		if !done || !seen(d.EventID) {
			h.early = append(h.early, d.EventID)
		}
	}
}

func (h *handler) Sync() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.failSync {
		return errors.New("disk full")
	}
	h.syncs++
	h.synced = len(h.events)
	return nil
}

func (h *handler) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.events)
}

type fixture struct {
	st    *objstoretest.Faulty
	ar    *archive.Archive
	boots int
}

func newFixture(t *testing.T, partitions int) *fixture {
	t.Helper()
	st, err := objstore.NewFile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{st: &objstoretest.Faulty{Store: st}}
	if f.ar, err = archive.Open(t.Context(), f.st, "default", partitions); err != nil {
		t.Fatal(err)
	}
	return f
}

// write appends n events with a new boot of ingA and returns their ids.
func (f *fixture) write(t *testing.T, n int) []string {
	t.Helper()
	f.boots++
	id := archive.Instance{ID: ingA.ID, Boot: fmt.Sprint("boot-", f.boots)}
	w, err := f.ar.NewWriter(id, archive.WriterConfig{MaxSegmentEvents: 5, MaxSegmentAge: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			ev := &ingest.Event{
				Signal: model.Traces, Protocol: ingest.ProtocolOTLP, Received: time.Now(),
				Canonical: fmt.Appendf(nil, "payload-%d", i), Items: 1,
			}
			if err := w.Append(t.Context(), ev); err != nil {
				t.Error(err)
			}
			ids[i] = ev.ID
		})
	}
	wg.Wait()
	w.Close(t.Context())
	return ids
}

// segments writes n events of ingB, each in its own segment.
func (f *fixture) segments(t *testing.T, n int) {
	t.Helper()
	w, err := f.ar.NewWriter(ingB, archive.WriterConfig{MaxSegmentAge: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	for range n { // each one waits for its commit
		if err := w.Append(t.Context(), event()); err != nil {
			t.Fatal(err)
		}
	}
	w.Close(t.Context())
}

// checkpointed sums the checkpoint events of all streams.
func (f *fixture) checkpointed(t *testing.T) uint64 {
	t.Helper()
	var n uint64
	for p := range f.ar.Partitions() {
		streams, err := f.ar.Streams(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range streams {
			cp, err := f.ar.Checkpoint(t.Context(), p, s)
			if err != nil {
				t.Fatal(err)
			}
			n += cp.Events
		}
	}
	return n
}

func TestProcess(t *testing.T) {
	f := newFixture(t, 4)
	f.write(t, 40)
	h := &handler{}
	a := New(f.ar, anaX, h, Config{CommitEvery: time.Nanosecond, Batch: 2})
	for range 20 {
		a.Step(t.Context(), time.Now())
	}
	if h.count() != 40 || h.synced != 40 {
		t.Fatalf("handled %d, synced %d, want 40", h.count(), h.synced)
	}
	if got := f.checkpointed(t); got != 40 {
		t.Errorf("checkpoints count %d events, want 40", got)
	}
	if a.Stats.Leases.Load() != 4 || a.Stats.Events.Load() != 40 {
		t.Errorf("leases %d, events %d", a.Stats.Leases.Load(), a.Stats.Events.Load())
	}
	// Nothing new: no more work.
	syncs := h.syncs
	a.Step(t.Context(), time.Now())
	if h.syncs != syncs {
		t.Error("a step without new segments saved the results")
	}
}

func TestSyncBeforeCheckpoint(t *testing.T) {
	f := newFixture(t, 1)
	f.write(t, 10)
	h := &handler{failSync: true}
	a := New(f.ar, anaX, h, Config{CommitEvery: time.Nanosecond, Batch: 100})
	a.Step(t.Context(), time.Now())
	if got := f.checkpointed(t); got != 0 || a.Stats.Errors.Load() == 0 {
		t.Fatalf("checkpoint at %d events after a failed save", got)
	}
	h.mu.Lock()
	h.failSync = false
	h.mu.Unlock()
	a.Step(t.Context(), time.Now())
	if got := f.checkpointed(t); got != 10 {
		t.Errorf("checkpoint at %d events after the save, want 10", got)
	}
	if h.count() != 10 || a.Stats.Duplicates.Load() != 0 {
		t.Errorf("handled %d, duplicates %d: the retry must not read again", h.count(), a.Stats.Duplicates.Load())
	}
}

func TestCommitInterval(t *testing.T) {
	f := newFixture(t, 1)
	f.write(t, 10)
	h := &handler{}
	a := New(f.ar, anaX, h, Config{CommitEvery: 50 * time.Millisecond})
	a.Step(t.Context(), time.Now())
	if h.count() != 10 || h.syncs != 0 || f.checkpointed(t) != 0 {
		t.Fatalf("handled %d, syncs %d before the interval", h.count(), h.syncs)
	}
	time.Sleep(60 * time.Millisecond)
	a.Step(t.Context(), time.Now())
	if h.syncs != 1 || f.checkpointed(t) != 10 {
		t.Errorf("syncs %d, checkpoint %d after the interval", h.syncs, f.checkpointed(t))
	}
}

func TestRestartFromCheckpoint(t *testing.T) {
	f := newFixture(t, 2)
	f.write(t, 20)
	h1 := &handler{}
	a1 := New(f.ar, anaX, h1, Config{CommitEvery: time.Nanosecond})
	a1.Step(t.Context(), time.Now())
	a1.release(t.Context())
	f.write(t, 10) // the next boot of the ingestor writes a new stream
	h2 := &handler{}
	a2 := New(f.ar, archive.Instance{ID: anaX.ID, Boot: "boot-2"}, h2, Config{CommitEvery: time.Nanosecond})
	a2.Step(t.Context(), time.Now())
	if h2.count() != 10 {
		t.Errorf("the next boot handled %d events, want only the 10 new ones", h2.count())
	}
}

func TestBadEvent(t *testing.T) {
	f := newFixture(t, 1)
	ids := f.write(t, 5)
	h := &handler{bad: map[string]bool{ids[2]: true}}
	a := New(f.ar, anaX, h, Config{CommitEvery: time.Nanosecond})
	a.Step(t.Context(), time.Now())
	if a.Stats.Failed.Load() != 1 || h.count() != 4 {
		t.Errorf("failed %d, handled %d", a.Stats.Failed.Load(), h.count())
	}
	if b := a.BadEvents(); len(b) != 1 || b[0].ID != ids[2] || b[0].Error == "" {
		t.Errorf("bad events %+v", b)
	}
	if got := f.checkpointed(t); got != 4 {
		t.Errorf("checkpoint counts %d, want 4: the bad event is skipped", got)
	}
}

func TestShareAndTakeOver(t *testing.T) {
	f := newFixture(t, 4)
	f.write(t, 40)
	hx, hy := &handler{}, &handler{}
	x := New(f.ar, anaX, hx, Config{CommitEvery: time.Nanosecond, MaxPartitions: 2})
	y := New(f.ar, anaY, hy, Config{CommitEvery: time.Nanosecond})
	x.Step(t.Context(), time.Now())
	y.Step(t.Context(), time.Now())
	if x.Stats.Leases.Load() != 2 || y.Stats.Leases.Load() != 2 {
		t.Fatalf("leases x %d, y %d, want 2 each", x.Stats.Leases.Load(), y.Stats.Leases.Load())
	}
	if hx.count()+hy.count() != 40 {
		t.Errorf("handled %d+%d, want 40", hx.count(), hy.count())
	}
	x.release(t.Context())
	y.Step(t.Context(), time.Now())
	if y.Stats.Leases.Load() != 4 {
		t.Errorf("y holds %d leases after x stopped, want 4", y.Stats.Leases.Load())
	}
}

func TestLeaseLost(t *testing.T) {
	f := newFixture(t, 1)
	f.write(t, 5)
	h := &handler{}
	x := New(f.ar, anaX, h, Config{CommitEvery: time.Nanosecond, LeaseTTL: time.Second})
	x.Step(t.Context(), time.Now())
	// x stops renewing; y takes the expired lease.
	later := time.Now().Add(2 * time.Second)
	if _, err := f.ar.Acquire(t.Context(), 0, anaY, time.Minute, later); err != nil {
		t.Fatal(err)
	}
	f.write(t, 5)
	x.Step(t.Context(), later)
	if x.Stats.LeasesLost.Load() != 1 || x.Stats.Leases.Load() != 0 {
		t.Errorf("lost %d, held %d", x.Stats.LeasesLost.Load(), x.Stats.Leases.Load())
	}
}

func TestStorageFailure(t *testing.T) {
	f := newFixture(t, 1)
	f.write(t, 10)
	f.st.SetFail(func(op, _ string) error {
		if op == "get" {
			return errors.New("timeout")
		}
		return nil
	})
	h := &handler{}
	a := New(f.ar, anaX, h, Config{CommitEvery: time.Nanosecond})
	a.Step(t.Context(), time.Now())
	if a.Stats.Errors.Load() == 0 || h.count() != 0 {
		t.Fatalf("errors %d, handled %d", a.Stats.Errors.Load(), h.count())
	}
	f.st.SetFail(nil)
	for range 3 {
		a.Step(t.Context(), time.Now())
	}
	if h.count() != 10 {
		t.Errorf("handled %d after the storage came back, want 10", h.count())
	}
}

func TestCompactAndExpire(t *testing.T) {
	f := newFixture(t, 1)
	f.write(t, 30)
	h := &handler{}
	a := New(f.ar, anaX, h, Config{CommitEvery: time.Nanosecond, Batch: 100, CompactEvery: time.Nanosecond})
	a.Step(t.Context(), time.Now()) // processes; the compaction runs after the checkpoint moved
	a.upkeep.Wait()
	if a.Stats.Compacted.Load() < 2 {
		t.Fatalf("compacted %d segments, want at least 2", a.Stats.Compacted.Load())
	}
	a.cfg.MaxAge = time.Nanosecond
	a.maint = time.Time{}
	a.Step(t.Context(), time.Now())
	a.upkeep.Wait()
	if a.Stats.Expired.Load() == 0 {
		t.Error("the retention removed nothing")
	}
	if h.count() != 30 {
		t.Errorf("handled %d, want 30", h.count())
	}
}

// gate counts the compactions that run at the same time. Each one waits
// until want of them are there, or until ctx ends.
type gate struct {
	objstore.Store
	want    int
	mu      sync.Mutex
	now     int
	most    int
	reached chan struct{}
}

func (g *gate) Get(ctx context.Context, key string, maxBytes int64) ([]byte, objstore.Object, error) {
	if !strings.Contains(key, "/cmpstate/") {
		return g.Store.Get(ctx, key, maxBytes)
	}
	g.mu.Lock()
	g.now++
	if g.now > g.most {
		if g.most = g.now; g.most == g.want {
			close(g.reached)
		}
	}
	g.mu.Unlock()
	select {
	case <-g.reached:
	case <-ctx.Done():
	}
	b, o, err := g.Store.Get(context.WithoutCancel(ctx), key, maxBytes)
	g.mu.Lock()
	g.now--
	g.mu.Unlock()
	return b, o, err
}

func TestCompactParallel(t *testing.T) {
	for _, c := range []struct{ set, want int }{{0, 2}, {1, 1}, {4, 4}} {
		f := newFixture(t, 4)
		f.write(t, 80)
		a := New(f.ar, anaX, &handler{}, Config{CommitEvery: time.Nanosecond, Batch: 100, CompactParallel: c.set})
		a.Step(t.Context(), time.Now())
		g := &gate{Store: f.st.Store, want: c.want, reached: make(chan struct{})}
		f.st.Store = g
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		a.maintain(ctx, a.compactable())
		cancel()
		if g.most != c.want || a.Stats.Compacted.Load() < 8 {
			t.Errorf("parallelism %d: %d compactions at the same time, want %d; %d segments compacted",
				c.set, g.most, c.want, a.Stats.Compacted.Load())
		}
	}
}

func TestRunReleases(t *testing.T) {
	f := newFixture(t, 2)
	f.write(t, 4)
	a := New(f.ar, anaX, &handler{}, Config{CommitEvery: time.Nanosecond, Poll: time.Millisecond})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { a.Run(ctx); close(done) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	<-done
	if _, err := f.ar.Acquire(t.Context(), 0, anaY, time.Minute, time.Now()); err != nil {
		t.Errorf("the lease is not free after Run stopped: %v", err)
	}
}

func TestWindow(t *testing.T) {
	w := newWindow(2)
	w.put("a", handled{1, 1})
	w.put("b", handled{1, 1})
	w.put("a", handled{1, 2}) // a new place, not a new entry
	if at, ok := w.get("a"); !ok || at.gen != 2 {
		t.Fatalf("window does not remember: %+v %v", at, ok)
	}
	w.put("c", handled{}) // evicts a
	if _, ok := w.get("a"); ok || len(w.ids) != 2 {
		t.Error("window kept more than its size")
	}
}

// peers is a count of live analyzers that a test changes.
type peers struct {
	mu sync.Mutex
	n  int
}

func (p *peers) set(n int) { p.mu.Lock(); p.n = n; p.mu.Unlock() }

func (p *peers) count(context.Context) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.n, nil
}

// An analyzer that crashes keeps its leases until they expire. With a
// fair share of 2 of 4 partitions, the other analyzer must still take them,
// and give them back when a new boot of the first one comes up.
func TestTakeOverOfCrashedShare(t *testing.T) {
	f := newFixture(t, 4)
	f.write(t, 40)
	live := &peers{n: 2}
	cfg := Config{CommitEvery: time.Nanosecond, LeaseTTL: time.Second, StepTimeout: time.Minute, Peers: live.count}
	hx, hy := &handler{}, &handler{}
	x := New(f.ar, anaX, hx, cfg)
	y := New(f.ar, anaY, hy, cfg)
	now := time.Now()
	x.Step(t.Context(), now)
	y.Step(t.Context(), now)
	if x.Stats.Leases.Load() != 2 || y.Stats.Leases.Load() != 2 {
		t.Fatalf("leases x %d, y %d, want 2 each", x.Stats.Leases.Load(), y.Stats.Leases.Load())
	}
	// x crashes: no release, no more steps. Its status goes stale.
	live.set(1)
	f.write(t, 40)
	later := now.Add(2 * time.Second)
	y.Step(t.Context(), later)
	if y.Stats.Leases.Load() != 4 {
		t.Fatalf("y holds %d leases after x crashed, want 4", y.Stats.Leases.Load())
	}
	if got := hx.count() + hy.count(); got < 80 {
		t.Errorf("handled %d events, want all 80", got)
	}
	// A new boot of x comes up.
	live.set(2)
	x2 := New(f.ar, archive.Instance{ID: anaX.ID, Boot: "boot-2"}, &handler{}, cfg)
	even := later.Add(2 * time.Second)
	y.Step(t.Context(), even)
	if y.Stats.Leases.Load() != 2 {
		t.Fatalf("y holds %d leases after x came back, want 2", y.Stats.Leases.Load())
	}
	x2.Step(t.Context(), even)
	if x2.Stats.Leases.Load() != 2 {
		t.Errorf("the new boot of x holds %d leases, want 2", x2.Stats.Leases.Load())
	}
	if f.checkpointed(t) != 80 {
		t.Errorf("checkpoints count %d events, want 80", f.checkpointed(t))
	}
}

// Without a count of the live analyzers (an error), the analyzer takes
// all partitions up to max_partitions.
func TestShareWithoutPeers(t *testing.T) {
	f := newFixture(t, 4)
	cfg := Config{MaxPartitions: 2, Peers: func(context.Context) (int, error) { return 0, errors.New("storage down") }}
	x := New(f.ar, anaX, &handler{}, cfg)
	x.Step(t.Context(), time.Now())
	if x.Stats.Leases.Load() != 2 {
		t.Errorf("x holds %d leases, want 2", x.Stats.Leases.Load())
	}
	if x.Stats.Errors.Load() == 0 {
		t.Error("the failed count is not counted as an error")
	}
}

// An analyzer that joins later gets its fair share without a config
// change: the busy analyzer gives leases back once the new count settled.
func TestJoinedAnalyzerGetsFairShare(t *testing.T) {
	f := newFixture(t, 4)
	live := &peers{n: 1}
	cfg := Config{CommitEvery: time.Nanosecond, LeaseTTL: time.Second, StepTimeout: time.Minute, Peers: live.count, Settle: time.Minute}
	x := New(f.ar, anaX, &handler{}, cfg)
	now := time.Now()
	x.Step(t.Context(), now)
	if x.Stats.Leases.Load() != 4 {
		t.Fatalf("x alone holds %d leases, want 4", x.Stats.Leases.Load())
	}
	live.set(2)
	y := New(f.ar, anaY, &handler{}, cfg)
	at := now
	for range 3 { // y is new: it starts with the count of 2
		at = at.Add(2 * time.Second)
		x.Step(t.Context(), at)
		y.Step(t.Context(), at)
	}
	if x.Stats.Leases.Load() != 4 || y.Stats.Leases.Load() != 0 {
		t.Fatalf("before the settle time: x %d, y %d, want 4 and 0", x.Stats.Leases.Load(), y.Stats.Leases.Load())
	}
	at = at.Add(time.Minute)
	x.Step(t.Context(), at)
	y.Step(t.Context(), at)
	if x.Stats.Leases.Load() != 2 || y.Stats.Leases.Load() != 2 {
		t.Fatalf("after the settle time: x %d, y %d, want 2 each", x.Stats.Leases.Load(), y.Stats.Leases.Load())
	}
}

// An analyzer that flaps up and down faster than the settle time moves
// no leases.
func TestFlappingAnalyzerMovesNoLeases(t *testing.T) {
	f := newFixture(t, 4)
	live := &peers{n: 1}
	cfg := Config{CommitEvery: time.Nanosecond, LeaseTTL: time.Second, StepTimeout: time.Minute, Peers: live.count, Settle: time.Minute}
	x := New(f.ar, anaX, &handler{}, cfg)
	at := time.Now()
	for i := range 40 { // 80 seconds: up 10 s, down 10 s
		live.set(1 + i/5%2)
		x.Step(t.Context(), at)
		if x.Stats.Leases.Load() != 4 {
			t.Fatalf("step %d: x holds %d leases, want 4", i, x.Stats.Leases.Load())
		}
		at = at.Add(2 * time.Second)
	}
}

// With max_partitions, the share is capped.
func TestShareCap(t *testing.T) {
	f := newFixture(t, 4)
	x := New(f.ar, anaX, &handler{}, Config{MaxPartitions: 3, Peers: (&peers{n: 1}).count})
	x.Step(t.Context(), time.Now())
	if x.Stats.Leases.Load() != 3 {
		t.Errorf("x holds %d leases, want 3", x.Stats.Leases.Load())
	}
}

func TestSettled(t *testing.T) {
	var s Settled
	t0 := time.Now()
	if s.Observe(2, t0, time.Minute) != 2 {
		t.Fatal("the first value counts at once")
	}
	if s.Observe(3, t0.Add(10*time.Second), time.Minute) != 2 || s.Observe(2, t0.Add(20*time.Second), time.Minute) != 2 {
		t.Fatal("a flap changed the value")
	}
	s.Observe(3, t0.Add(30*time.Second), time.Minute)
	if s.Observe(3, t0.Add(80*time.Second), time.Minute) != 2 {
		t.Fatal("changed before the settle time")
	}
	if s.Observe(3, t0.Add(91*time.Second), time.Minute) != 3 {
		t.Fatal("not changed after the settle time")
	}
	if s.Observe(1, t0.Add(92*time.Second), 0) != 1 {
		t.Fatal("settle 0 changes at once")
	}
}

// The deliveries of an event come after the event is complete, also in the
// same batch. They are no events: the counters and checkpoints skip them.
func TestDeliveriesFollowTheirEvents(t *testing.T) {
	f := newFixture(t, 2)
	w, err := f.ar.NewWriter(ingB, archive.WriterConfig{MaxSegmentAge: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		ev := event()
		if err := w.Append(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
		if err := w.AppendDeliveries(t.Context(), ev.Partition, []flow.Delivery{{EventID: ev.ID}}); err != nil {
			t.Fatal(err)
		}
	}
	w.Close(t.Context())
	h := &handler{}
	a := New(f.ar, anaX, h, Config{CommitEvery: time.Nanosecond, Batch: 100})
	a.Step(t.Context(), time.Now())
	if len(h.delivered) != 5 || len(h.early) != 0 || a.Stats.Events.Load() != 5 {
		t.Errorf("%d delivered, early %v, %d events; want 5, none, 5", len(h.delivered), h.early, a.Stats.Events.Load())
	}
}

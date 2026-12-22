package analyzer

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
)

// The latency of the storage must not add up over the streams: with 50 ms
// for each call, one step reads and commits 24 streams in a short time.
func TestSlowStorageStep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, 8)
		for range 3 {
			f.write(t, 100)
		}
		h := &handler{}
		a := New(f.ar, anaX, h, Config{CommitEvery: time.Nanosecond, Batch: 100, Results: newResults()})
		a.Step(t.Context(), time.Now()) // takes the leases
		for range 3 {
			f.write(t, 100)
		}
		f.st.SetDelay(50 * time.Millisecond)
		start := time.Now()
		a.Step(t.Context(), start)
		if got := f.checkpointed(t); got != 600 {
			t.Errorf("checkpoints at %d events, want 600", got)
		}
		// The calls of 24 new streams and 24 old ones, one after the
		// other, take more than 10 s.
		if d := time.Since(start); d > 7*time.Second {
			t.Errorf("the step took %s", d)
		}
	})
}

// A save that takes longer than a step and than a lease (big captures) must
// not stop the checkpoints, and must not lose the leases.
func TestLongSaveKeepsLeasesAndCheckpoints(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, 2)
		f.write(t, 20)
		h := &slowSync{wait: 70 * time.Second}
		a := New(f.ar, anaX, h, Config{CommitEvery: time.Nanosecond, Batch: 100, LeaseTTL: 30 * time.Second})
		time.Sleep(time.Second) // the commit is due
		a.Step(t.Context(), time.Now())
		if got := f.checkpointed(t); got != 20 || a.Stats.LeasesLost.Load() != 0 {
			t.Errorf("checkpoints at %d events, %d leases lost; want 20 and 0", got, a.Stats.LeasesLost.Load())
		}
		if _, err := f.ar.Acquire(t.Context(), 0, anaY, time.Minute, time.Now()); err == nil {
			t.Error("another analyzer took a lease during the save")
		}
	})
}

type slowSync struct {
	handler
	wait time.Duration
}

func (h *slowSync) Sync() error {
	time.Sleep(h.wait)
	return h.handler.Sync()
}

// The maintenance runs beside the steps, compacts all processed segments,
// and does not read the manifests of the segments that it keeps.
func TestMaintenanceBesideSteps(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, 1)
		w, err := f.ar.NewWriter(ingB, archive.WriterConfig{MaxSegmentAge: time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		for range 20 { // each one waits for its commit: 20 segments
			if err := w.Append(t.Context(), event()); err != nil {
				t.Fatal(err)
			}
		}
		w.Close(t.Context())
		h := &handler{}
		cfg := Config{CommitEvery: time.Nanosecond, Batch: 100, CompactEvery: time.Minute, MaxAge: time.Hour}
		cfg.Compact.MaxSegments = 8
		a := New(f.ar, anaX, h, cfg)
		time.Sleep(time.Second)
		a.maint = time.Now() // not in the first step
		a.Step(t.Context(), time.Now())
		segments := a.Stats.Segments.Load()
		if segments != 20 {
			t.Fatalf("%d segments, want 20", segments)
		}
		f.st.SetDelay(100 * time.Millisecond)
		a.maint = time.Time{}
		start := time.Now()
		a.Step(t.Context(), start)
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("the step waited %s for the maintenance", d)
		}
		a.upkeep.Wait()
		if n := a.Stats.Compacted.Load(); n+1 < segments {
			t.Errorf("compacted %d segments in one run, want all %d", n, segments)
		}

		f.st.SetDelay(0)
		f.write(t, 200)
		a.Step(t.Context(), time.Now())
		var reads atomic.Int32
		f.st.SetFail(func(op, key string) error {
			if op == "get" && (strings.Contains(key, "/man/") || strings.Contains(key, "/cmp/")) {
				reads.Add(1)
			}
			return nil
		})
		l := a.leaseOf(0)
		if _, err := f.ar.Expire(t.Context(), l, time.Hour, time.Now()); err != nil {
			t.Fatal(err)
		}
		if n := reads.Load(); n > 2 { // the first one of each stream
			t.Errorf("a retention run without old segments read %d manifests", n)
		}
	})
}

// While a stream has a backlog, Run does not wait for the next poll.
func TestBacklogWithoutWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, 1)
		f.write(t, 200)
		h := &handler{}
		a := New(f.ar, anaX, h, Config{Poll: time.Minute, Batch: 2, LeaseTTL: time.Hour})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { a.Run(ctx); close(done) }()
		defer func() { cancel(); <-done }()
		time.Sleep(10 * time.Second)
		if h.count() != 200 {
			t.Errorf("handled %d events before the second poll, want 200", h.count())
		}
	})
}

// A maintenance run whose lease went to another analyzer stops without an
// effect on the leases of the steps.
func TestMaintenanceWithoutLease(t *testing.T) {
	f := newFixture(t, 1)
	f.write(t, 30)
	a := New(f.ar, anaX, &handler{}, Config{CommitEvery: time.Nanosecond, Batch: 100})
	a.Step(t.Context(), time.Now())
	old := a.leases.Load()
	if err := f.ar.Release(t.Context(), a.held[0], time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ar.Acquire(t.Context(), 0, anaY, time.Hour, time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	a.leases.Store(old)
	a.maintain(t.Context(), a.compactable())
	if a.Stats.Compacted.Load() != 0 || a.Stats.Errors.Load() == 0 {
		t.Errorf("compacted %d segments, %d errors", a.Stats.Compacted.Load(), a.Stats.Errors.Load())
	}
	a.leases.Store(&[]archive.Lease{})
	if more, err := a.compactOnce(t.Context(), 0, archive.Stream{}); more || err != nil {
		t.Errorf("compaction without a lease: %v, %v", more, err)
	}
	if err := a.expire(t.Context(), 0); err != nil {
		t.Error(err)
	}
}

// A step that has no time to read a full batch uses the segments that it
// read: a backlog ends also when no step can read a full batch.
func TestVerySlowStorageEndsBacklog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, 2)
		f.write(t, 400)
		h := &handler{}
		a := New(f.ar, anaX, h, Config{CommitEvery: time.Nanosecond, Batch: 100, Parallel: 2, LeaseTTL: 12 * time.Second})
		f.st.SetDelay(700 * time.Millisecond)
		steps := 0
		for ; steps < 100 && f.checkpointed(t) < 400; steps++ {
			a.Step(t.Context(), time.Now())
		}
		if got := f.checkpointed(t); got != 400 {
			t.Fatalf("checkpoints at %d events after %d steps, want 400", got, steps)
		}
		if steps < 3 {
			t.Errorf("%d steps: the storage was too fast for this test", steps)
		}
	})
}

// Many partitions that other analyzers hold, on a slow storage: a look at
// all leases takes longer than a step. The analyzer still finds the free
// partitions and processes the ones that it has.
func TestSlowStorageManyLeases(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, 32)
		f.write(t, 320)
		for p := range 30 {
			if _, err := f.ar.Acquire(t.Context(), p, anaY, time.Hour, time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		h := &handler{}
		a := New(f.ar, anaX, h, Config{CommitEvery: time.Nanosecond, LeaseTTL: 12 * time.Second, Parallel: 2})
		f.st.SetDelay(500 * time.Millisecond)
		for range 10 {
			a.Step(t.Context(), time.Now())
		}
		if n := a.Stats.Leases.Load(); n != 2 {
			t.Errorf("%d leases, want the 2 free ones", n)
		}
		if h.count() == 0 {
			t.Error("no event processed")
		}
	})
}

package analyzer

import (
	"runtime"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/eenchev/otel-swissknife/internal/ingest"
)

// slowHandler counts the events that it handles at the same time.
type slowHandler struct {
	handler
	busy, done atomic.Int64
	most       int64
	early      atomic.Bool // a Sync ran before the end of the work
}

func (h *slowHandler) Handle(*ingest.Event, Work) error {
	n := h.busy.Add(1)
	defer h.busy.Add(-1)
	h.mu.Lock()
	h.most = max(h.most, n)
	h.mu.Unlock()
	time.Sleep(5 * time.Millisecond)
	h.done.Add(1)
	return nil
}

func (h *slowHandler) Sync() error {
	if h.busy.Load() != 0 {
		h.early.Store(true)
	}
	return nil
}

// The analyzer handles one event for each CPU at the same time, and saves
// only after all of them are complete.
func TestHandlesInParallel(t *testing.T) {
	f := newFixture(t, 2)
	f.write(t, 60)
	h := &slowHandler{}
	a := New(f.ar, anaX, h, Config{CommitEvery: time.Nanosecond, Batch: 8})
	for range 20 {
		a.Step(t.Context(), time.Now())
	}
	if h.done.Load() != 60 || h.early.Load() || f.checkpointed(t) != 60 {
		t.Errorf("handled %d, early save %v, checkpoints count %d; want 60", h.done.Load(), h.early.Load(), f.checkpointed(t))
	}
	if cpus := int64(runtime.GOMAXPROCS(0)); h.most > cpus || (cpus > 1 && h.most < 2) {
		t.Errorf("%d events at the same time with %d CPUs", h.most, cpus)
	}
}

func TestCrewLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCrew()
		start := time.Now()
		for range 3 * cap(c.free) {
			c.run(func() { time.Sleep(time.Second) })
		}
		c.wg.Wait()
		if d := time.Since(start); d != 3*time.Second {
			t.Errorf("3 rounds of work took %s", d)
		}
	})
}

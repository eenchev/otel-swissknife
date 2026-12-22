package analyzer

import (
	"context"
	"maps"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// counter counts the storage calls by operation and area ("list man").
type counter struct {
	mu sync.Mutex
	n  map[string]int
}

func (f *fixture) count() *counter {
	c := &counter{n: map[string]int{}}
	f.st.SetFail(func(op, key string) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		if op == "dirs" {
			op = "list"
		}
		c.n[op+" "+strings.Split(key, "/")[3]]++ // ingress/v1/<tenant>/<area>
		return nil
	})
	return c
}

func (c *counter) reset() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	old := maps.Clone(c.n)
	clear(c.n)
	return old
}

// stepFor runs a step each second for d, as Run does.
func stepFor(t *testing.T, a *Analyzer, d time.Duration) {
	t.Helper()
	for range int(d / time.Second) {
		a.Step(t.Context(), time.Now())
		a.upkeep.Wait()
		time.Sleep(time.Second)
	}
}

func event() *ingest.Event {
	return &ingest.Event{
		Signal: model.Traces, Protocol: ingest.ProtocolOTLP, Received: time.Now(), Canonical: []byte("x"), Items: 1,
	}
}

// An idle analyzer reads the next segment of each stream by its key and
// lists rarely. Quiet streams (of ended ingestors) cost still less.
func TestIdleCalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const parts = 4
		f := newFixture(t, parts)
		f.write(t, 200)
		f.write(t, 200)
		h := &handler{}
		a := New(f.ar, anaX, h, Config{
			CommitEvery: time.Second, Batch: 100, Rare: 10 * time.Second, LeaseTTL: 30 * time.Second,
			CompactEvery: time.Minute, MaxAge: 24 * time.Hour,
			Peers: func(context.Context) (int, error) { return 1, nil },
		})
		stepFor(t, a, 2*time.Minute)
		if h.count() != 400 {
			t.Fatalf("handled %d events, want 400", h.count())
		}
		c := f.count()
		stepFor(t, a, time.Minute)
		got := c.reset()
		// 2 streams in each partition: one read each second.
		if n := got["get man"]; n < 2*parts*55 || n > 2*parts*65 {
			t.Errorf("%d reads of the next manifests in a minute, want about %d", n, 2*parts*60)
		}
		// One listing of each partition in 5 to 10 seconds.
		if n := got["list man"]; n > parts*13 {
			t.Errorf("%d listings in a minute, want at most %d", n, parts*13)
		}
		if n := got["list cmp"] + got["get cmpstate"]; n != 0 {
			t.Errorf("%d calls of the compaction with nothing to merge", n)
		}
		time.Sleep(coldAfter)
		stepFor(t, a, 20*time.Second)
		c.reset()
		stepFor(t, a, time.Minute)
		if n := c.reset()["get man"]; n > 2*parts*13 {
			t.Errorf("%d reads in a minute for quiet streams, want at most %d", n, 2*parts*13)
		}
	})
}

// A new segment of a quiet stream and a new ingestor both show in at most
// Rare.
func TestQuietStreamWakes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, 1)
		w, err := f.ar.NewWriter(archive.Instance{ID: "ing-q", Boot: "boot-1"}, archive.WriterConfig{})
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close(t.Context())
		h := &handler{}
		a := New(f.ar, anaX, h, Config{CommitEvery: time.Second, Rare: 10 * time.Second})
		want := 0
		add := func(what string) {
			t.Helper()
			want++
			stepFor(t, a, 11*time.Second)
			if h.count() != want {
				t.Fatalf("%s: handled %d events, want %d", what, h.count(), want)
			}
		}
		appendOne := func() {
			t.Helper()
			if err := w.Append(t.Context(), event()); err != nil {
				t.Fatal(err)
			}
		}
		appendOne()
		add("first segment")
		appendOne()
		a.Step(t.Context(), time.Now())
		if h.count() != 2 {
			t.Error("a step does not see the next segment of an active stream")
		}
		add("active stream")
		stepFor(t, a, coldAfter+time.Minute)
		appendOne()
		add("quiet stream")
		f.write(t, 1)
		add("new ingestor")
	})
}

// An analyzer below its share does not read all leases at each step, and
// takes a free lease in at most Rare.
func TestLeaseLooks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, 4)
		x := New(f.ar, anaX, &handler{}, Config{MaxPartitions: 2, Rare: 10 * time.Second})
		y := New(f.ar, anaY, &handler{}, Config{Rare: 10 * time.Second})
		x.Step(t.Context(), time.Now())
		y.Step(t.Context(), time.Now())
		c := f.count()
		y.Step(t.Context(), time.Now())
		if n := c.reset()["get leases"]; n != 0 {
			t.Errorf("%d lease reads right after the last look", n)
		}
		x.release(t.Context())
		stepFor(t, y, 11*time.Second)
		if n := y.Stats.Leases.Load(); n != 4 {
			t.Errorf("y holds %d leases, want 4", n)
		}
	})
}

// Without the compaction, the retention still runs.
func TestRetentionWithoutCompaction(t *testing.T) {
	f := newFixture(t, 1)
	f.write(t, 30)
	a := New(f.ar, anaX, &handler{}, Config{
		CommitEvery: time.Nanosecond, Batch: 100, CompactEvery: time.Nanosecond, NoCompact: true, MaxAge: time.Nanosecond,
	})
	a.Step(t.Context(), time.Now())
	a.upkeep.Wait()
	if a.Stats.Compacted.Load() != 0 || a.Stats.Expired.Load() == 0 {
		t.Errorf("compacted %d, expired %d", a.Stats.Compacted.Load(), a.Stats.Expired.Load())
	}
}

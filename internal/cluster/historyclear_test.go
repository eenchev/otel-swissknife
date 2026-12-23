package cluster

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/eenchev/otel-swissknife/internal/history"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/registry"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// The removal on Main hides the steps from before it at once, also of an
// ingestor that does not run. A running ingestor removes its own history one
// time; Main then shows all that it has.
//
// The clock is the one of synctest: Main keeps the sums of an hour that
// ended, thus the time of the hour must not change the test.
func TestClearHistory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := store(t)
		now := time.Now().Add(20 * time.Minute)
		time.Sleep(time.Until(now))
		writeHistory(t, st, registry.RoleIngestor, "ing-a", 7, time.Millisecond, now)
		writeHistory(t, st, registry.RoleIngestor, "gone", 3, time.Millisecond, now)
		h := NewHistory(st, "default")
		clock := now.Add(3 * time.Minute)
		h.now = func() time.Time { return clock }
		items := func() uint64 {
			t.Helper()
			res, err := mainEngine(t, h).Query(history.Query{Signal: model.Traces, From: now.Add(-10 * time.Minute)}, clock)
			if err != nil {
				t.Fatal(err)
			}
			return res.Totals.Items
		}
		if n := items(); n != 10 {
			t.Fatalf("%d items before the removal", n)
		}
		if err := h.ClearAll(t.Context(), "jane", clock); err != nil {
			t.Fatal(err)
		}
		if n := items(); n != 0 {
			t.Errorf("%d items after the removal", n)
		}
		if us, err := h.Usage(); err != nil || len(us) != 0 {
			t.Errorf("usage %+v %v", us, err)
		}

		rs, err := NewResetStore(st, "default")
		if err != nil {
			t.Fatal(err)
		}
		b, err := StatsBlobs(st, "default", registry.RoleIngestor, "ing-a")
		if err != nil {
			t.Fatal(err)
		}
		cleaner := func(remove func(time.Time) error) *HistoryCleaner {
			return &HistoryCleaner{Resets: rs, Role: registry.RoleIngestor, Instance: "ing-a", Clear: remove}
		}
		// A failed removal gets no mark: the next step tries again.
		broken := errors.New("storage")
		if err := cleaner(func(time.Time) error { return broken }).Step(t.Context()); !errors.Is(err, broken) {
			t.Errorf("failed removal: %v", err)
		}
		n := 0
		c := cleaner(func(time.Time) error { n++; return storage.SharedHistory(b).Clear() })
		for range 2 {
			if err := c.Step(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		// A restart does not remove the new history.
		if err := cleaner(func(time.Time) error { n++; return nil }).Step(t.Context()); err != nil || n != 1 {
			t.Errorf("%d removals, %v", n, err)
		}
		// New steps show, also when they start before the removal.
		writeHistory(t, st, registry.RoleIngestor, "ing-a", 5, time.Millisecond, now)
		clock = clock.Add(clearsTTL)
		if n := items(); n != 5 {
			t.Errorf("%d new items, want 5", n)
		}
	})
}

// A live record from before the removal still has the old steps in progress.
func TestHideOldProgress(t *testing.T) {
	at := time.Unix(1000, 0)
	c := historyClears{at: at, marks: map[string]clearMark{"a": {Time: at, Done: at.Add(time.Second)}}}
	rows := []storage.HistoryRow{{Time: at.Add(-time.Minute)}}
	for updated, want := range map[time.Time]int{at: 0, at.Add(2 * time.Second): 1} {
		if got := c.hide("a", rows, updated); len(got) != want {
			t.Errorf("record of %v: %d rows, want %d", updated, len(got), want)
		}
	}
	if got := c.hide("b", rows, time.Time{}); len(got) != 0 {
		t.Errorf("no mark: %d rows", len(got))
	}
	if got := (historyClears{}).hide("a", rows, time.Time{}); len(got) != 1 {
		t.Errorf("no removal: %d rows", len(got))
	}
}

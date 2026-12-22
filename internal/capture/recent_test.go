package capture

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

func sampled(t *testing.T, name string, maxItems int) *Manager {
	t.Helper()
	m := NewManager(1000, "")
	m.SetIdentity(testID(t, name))
	if err := m.SampleTails(maxItems, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	return m
}

func recentOf(t *testing.T, ms ...*Manager) []storage.Capture {
	t.Helper()
	var out []storage.Capture
	for _, m := range ms {
		cs, err := m.RecentTails(1 << 20)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, cs...)
	}
	return out
}

// Main shows the items of all analyzers in its live tail, gives them the
// answers that come later, and keeps them when the analyzers drop them.
func TestRefreshTails(t *testing.T) {
	a, b := sampled(t, "an-a", 10), sampled(t, "an-b", 10)
	offerEvent(a, "a1")
	offerEvent(b, "b1")
	main := NewManager(100, "")
	main.SetIdentity(testID(t, "main"))
	main.RefreshTails(recentOf(t, a, b))
	s := tailOf(t, main, model.Traces)
	want := map[string]string{"a1": flow.StatePending, "b1": flow.StatePending}
	if got := statuses(s); !maps.Equal(got, want) {
		t.Fatalf("items = %v, want %v", got, want)
	}
	seqs := map[string]uint64{}
	for _, r := range s.Records() {
		seqs[r.Name] = r.Seq
	}

	a.Deliver(delivery("a1", flow.StateOK), all)
	offerEvent(a, "a2")
	tailOf(t, b, model.Traces).clear()
	offerEvent(b, "b2")
	main.RefreshTails(recentOf(t, a, b))
	want = map[string]string{
		"a1": flow.StateOK, "a2": flow.StatePending, "b1": flow.StatePending, "b2": flow.StatePending,
	}
	if got := statuses(s); !maps.Equal(got, want) {
		t.Errorf("items = %v, want %v", got, want)
	}
	for _, r := range s.Records() {
		if old, ok := seqs[r.Name]; ok && old != r.Seq {
			t.Errorf("%s: seq %d, before %d", r.Name, r.Seq, old)
		}
	}
	if in := s.Info(); in.Newest.IsZero() || in.Matched != 4 {
		t.Errorf("info = %+v, want the newest time and 4 matched", in)
	}

	main.RefreshTails(nil) // no record changed
	if got := len(s.Records()); got != 4 {
		t.Errorf("%d items after an empty refresh, want 4", got)
	}
}

// A paused tail does not change, and a cleared one gets no old item again.
func TestRefreshTailsPauseAndClear(t *testing.T) {
	a := sampled(t, "an-a", 10)
	offerEvent(a, "a1")
	main := NewManager(100, "")
	id := TailID(model.Traces)
	if err := main.SetPaused(id, true); err != nil {
		t.Fatal(err)
	}
	main.RefreshTails(recentOf(t, a))
	s := tailOf(t, main, model.Traces)
	if got := itemNames(s); len(got) != 0 {
		t.Errorf("a paused tail got %v", got)
	}
	if err := main.SetPaused(id, false); err != nil {
		t.Fatal(err)
	}
	main.RefreshTails(recentOf(t, a))
	if err := main.Clear(id); err != nil {
		t.Fatal(err)
	}
	offerEvent(a, "a2")
	main.RefreshTails(recentOf(t, a))
	if got := itemNames(s); !slices.Equal(got, []string{"a2"}) {
		t.Errorf("items after a clear = %v, want a2", got)
	}
}

// Two analyzers can process one event (a lease takeover): the live tail of
// Main shows its items once, also when the first copy is only on Main.
func TestRefreshTailsOneEvent(t *testing.T) {
	a, b := sampled(t, "an-a", 10), sampled(t, "an-b", 10)
	offerEvent(a, "x")
	offerEvent(b, "x")
	main := NewManager(100, "")
	main.RefreshTails(recentOf(t, a))
	main.RefreshTails(recentOf(t, b))
	if got := itemNames(tailOf(t, main, model.Traces)); !slices.Equal(got, []string{"x"}) {
		t.Errorf("items = %v, want one x", got)
	}
}

func TestSampleTails(t *testing.T) {
	m := sampled(t, "an-a", 20)
	for i := range 100 {
		offerEvent(m, fmt.Sprint("n", i))
	}
	s := tailOf(t, m, model.Traces)
	if in := s.Info(); in.Capacity != 20 || in.Stored < 10 || in.Stored > 12 || in.Matched != 100 {
		t.Errorf("info = %+v, want about 10 of 100 items", in)
	}
	cs := recentOf(t, m)
	if len(cs) != 1 || len(cs[0].Items) != s.Info().Buffered {
		t.Fatalf("tails = %d, want the one with items", len(cs))
	}
	size := int64(len(cs[0].Items[0].Data))
	few, err := m.RecentTails(size + size/2)
	if err != nil || len(few) != 1 || len(few[0].Items) != 1 {
		t.Errorf("RecentTails over the size limit: %+v %v, want 1 item", few, err)
	}

	off := sampled(t, "an-b", 0)
	offerEvent(off, "x")
	if cs := recentOf(t, off); len(cs) != 0 {
		t.Errorf("a disabled tail has %d records", len(cs))
	}
}

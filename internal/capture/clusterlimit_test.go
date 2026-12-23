package capture

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// limitRig is a store with the capture "c" of some analyzers, and a Main.
type limitRig struct {
	t    testing.TB
	dir  string
	main *Manager
}

func newLimitRig(tb testing.TB, limits Limits) *limitRig {
	tb.Helper()
	r := &limitRig{t: tb, dir: tb.TempDir(), main: NewManager(100, "")}
	r.main.SetStore(storage.NewFile(r.dir, testID(tb, "main")))
	d := catalogDef("c", 1)
	d.Limits = limits
	mustSync(tb, r.main, d)
	return r
}

func (r *limitRig) analyzer(name string) *Manager {
	r.t.Helper()
	m := ingestor(r.t, func(id storage.Identity) storage.Store { return storage.NewFile(r.dir, id) }, name)
	mustSync(r.t, m, r.main.Definitions()...)
	return m
}

// segments are the segment files of an analyzer.
func (r *limitRig) segments(analyzer string) []string {
	r.t.Helper()
	list, err := filepath.Glob(filepath.Join(r.dir, "c", analyzer, "*", "seg-*"))
	if err != nil {
		r.t.Fatal(err)
	}
	return list
}

func (r *limitRig) want(names ...string) {
	r.t.Helper()
	mustRefresh(r.t, r.main)
	s, _ := r.main.Session("c")
	if got := itemNames(s); !slices.Equal(got, names) {
		r.t.Fatalf("items = %v, want %v", got, names)
	}
}

func offerNames(m *Manager, names ...string) {
	for _, n := range names {
		offerTraces(m, flowReq(), spanNamed(n))
	}
}

// Main reads the segments with the newest max_items items of all analyzers,
// not the older ones. When the newer items go, it reads the older ones.
func TestRefreshReadsNewestOnly(t *testing.T) {
	r := newLimitRig(t, Limits{MaxItems: 3})
	var last *Manager
	for i := range 5 {
		last = r.analyzer(fmt.Sprintf("an-%d", i))
		offerNames(last, fmt.Sprintf("c-%da", i), fmt.Sprintf("c-%db", i))
		mustSave(t, last)
	}
	// A read of these would fail.
	hidden := map[string][]byte{}
	for i := range 3 {
		for _, f := range r.segments(fmt.Sprintf("an-%d", i)) {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			hidden[f] = b
			if err := os.WriteFile(f, make([]byte, len(b)), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(hidden) != 3 {
		t.Fatalf("%d segments", len(hidden))
	}
	r.want("c-4b", "c-4a", "c-3b")
	if s, _ := r.main.Session("c"); s.Counts().Stored != 10 {
		t.Errorf("stored %d: the counters are of all analyzers", s.Counts().Stored)
	}
	for f, b := range hidden {
		if err := os.WriteFile(f, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.RemoveAll(filepath.Join(r.dir, "c", "an-4")); err != nil {
		t.Fatal(err)
	}
	r.want("c-3b", "c-3a", "c-2b")
}

// The answers of the destinations are in the store like items. Main reads
// more until it has max_items items, and remembers how much it needs.
func TestRefreshReadsPastAnswers(t *testing.T) {
	r := newLimitRig(t, Limits{MaxItems: 2})
	a := r.analyzer("an-a")
	offerNames(a, "c-1", "c-2")
	mustSave(t, a)
	b := r.analyzer("an-b")
	offerEvent(b, "c-3")
	mustSave(t, b)
	b.Deliver(delivery("c-3", flow.StateOK), all)
	mustSave(t, b)
	r.want("c-3", "c-2")
	if r.main.reach["c"] != 2 {
		t.Errorf("reach = %d, want 2", r.main.reach["c"])
	}
	if s, _ := r.main.Session("c"); s.Records()[0].Status() != flow.StateOK {
		t.Error("the item has no answer")
	}
	r.want("c-3", "c-2")
	c := r.analyzer("an-c")
	offerNames(c, "c-4", "c-5", "c-6")
	mustSave(t, c)
	r.want("c-6", "c-5")
	if r.main.reach["c"] != 1 {
		t.Errorf("reach = %d, want 1: the newest items have no answers", r.main.reach["c"])
	}
}

// With stop_when_full, Main keeps the first items of the cluster.
func TestRefreshStopWhenFull(t *testing.T) {
	r := newLimitRig(t, Limits{MaxItems: 3, StopWhenFull: true})
	a, b := r.analyzer("an-a"), r.analyzer("an-b")
	offerNames(a, "c-1", "c-2")
	offerNames(b, "c-3", "c-4", "c-5", "c-6")
	offerNames(a, "c-7", "c-8")
	mustSave(t, a)
	mustSave(t, b)
	r.want("c-3", "c-2", "c-1")
	offerNames(a, "c-9")
	mustSave(t, a)
	r.want("c-3", "c-2", "c-1")
}

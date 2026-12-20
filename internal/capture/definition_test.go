package capture

import (
	"bytes"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func errorsDef() Definition {
	return Definition{
		ID: "errs", Name: "Errors", Signal: model.Traces,
		Match:    []Rule{{Field: "name", Op: "in", Values: []string{"a", "b"}}},
		Sampling: &Sampling{MaxItemsPerRequest: 100},
		Limits:   Limits{MaxItems: 5},
	}
}

// A catalog creates, reads, updates and deletes definitions with no
// session, and returns copies.
func TestCatalogLifecycle(t *testing.T) {
	c := NewCatalog()
	d, err := c.Create(errorsDef())
	if err != nil || d.Version != 1 {
		t.Fatalf("create: %+v, %v", d, err)
	}
	if _, err := c.Create(errorsDef()); err == nil {
		t.Error("a second create of the same id works")
	}
	if _, err := c.Create(Definition{Signal: "bogus"}); err == nil {
		t.Error("a bad signal is accepted")
	}
	if _, err := c.Create(Definition{Signal: model.Traces, Match: []Rule{{Field: "bogus"}}}); err == nil {
		t.Error("a bad rule is accepted")
	}
	if _, err := c.Create(Definition{ID: TailID(model.Logs), Signal: model.Logs}); err == nil {
		t.Error("a live tail id is accepted")
	}
	auto, err := c.Create(Definition{Signal: model.Logs})
	if err != nil || auto.ID == "" || auto.Name != auto.ID || auto.Limits.MaxItems != defaultMaxItems {
		t.Fatalf("defaults: %+v, %v", auto, err)
	}

	d.Match[0].Values[0] = "changed" // a copy: the catalog keeps "a"
	got, _ := c.Get("errs")
	if got.Match[0].Values[0] != "a" {
		t.Errorf("the caller changed the stored definition: %v", got.Match)
	}

	got.Name = "Errors 2"
	up, err := c.Update("errs", got)
	if err != nil || up.Version != 2 || up.Name != "Errors 2" {
		t.Fatalf("update: %+v, %v", up, err)
	}
	if _, err := c.Update("nope", got); !errors.Is(err, ErrNotFound) {
		t.Errorf("update of an unknown id: %v", err)
	}
	if l := c.List(); len(l) != 2 || l[0].ID != "errs" || l[1].ID != auto.ID {
		t.Errorf("list order %+v", l)
	}
	if err := c.Delete("errs"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get("errs"); !errors.Is(err, ErrNotFound) {
		t.Errorf("get after delete: %v", err)
	}
	if err := c.Delete("errs"); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
}

// A definition goes through JSON (to another instance) with no change.
func TestDefinitionIsTransferable(t *testing.T) {
	d, err := NewCatalog().Create(errorsDef())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var back Definition
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	b2, err := json.Marshal(back)
	if err != nil || !bytes.Equal(b, b2) {
		t.Errorf("round trip:\n%s\n%s", b, b2)
	}
}

// Two managers run the same definition. Each has its own buffer, counters
// and sequence numbers, and a change in one does not reach the other.
func TestIndependentManagers(t *testing.T) {
	def := errorsDef()
	a, b := NewManager(10, ""), NewManager(10, "")
	for _, m := range []*Manager{a, b} {
		if _, err := m.Create(def); err != nil {
			t.Fatal(err)
		}
	}
	def.Match[0].Values[0] = "x" // the managers keep their own copies
	req := flow.NewRequest(model.Traces, "grpc", "", "", 0, 3)
	offerTraces(a, req, spanNamed("a"), spanNamed("b"), spanNamed("c"))
	offerTraces(b, req, spanNamed("b"))

	sa, _ := a.Session("errs")
	sb, _ := b.Session("errs")
	if ia, ib := sa.Info(), sb.Info(); ia.Matched != 2 || ia.Buffered != 2 || ib.Matched != 1 || ib.Buffered != 1 {
		t.Fatalf("a %d/%d, b %d/%d", ia.Matched, ia.Buffered, ib.Matched, ib.Buffered)
	}
	if got := sb.Find(Query{}).Items[0].Seq; got != 1 {
		t.Errorf("b's first record has seq %d, want 1 (its own sequence)", got)
	}

	if err := a.SetPaused("errs", true); err != nil {
		t.Fatal(err)
	}
	offerTraces(b, req, spanNamed("a"))
	if ib := sb.Info(); ib.Paused || ib.Version != 1 || ib.Buffered != 2 {
		t.Errorf("b after a paused: %+v", ib)
	}
	if ia := sa.Info(); !ia.Paused || ia.Version != 2 {
		t.Errorf("a after pause: paused %v, version %d", ia.Paused, ia.Version)
	}
	if err := b.Delete("errs"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Session("errs"); err != nil {
		t.Errorf("a lost its capture after b deleted it: %v", err)
	}
}

// An update of the same signal keeps the items and counters (a new size
// keeps the newest items); a new signal starts again.
func TestUpdateKeepsOrResetsRuntime(t *testing.T) {
	m := NewManager(10, "")
	if _, err := m.Create(Definition{ID: "c", Signal: model.Traces}); err != nil {
		t.Fatal(err)
	}
	req := flow.NewRequest(model.Traces, "grpc", "", "", 0, 3)
	offerTraces(m, req, spanNamed("1"), spanNamed("2"), spanNamed("3"))
	s, _ := m.Session("c")

	info, err := m.Update("c", Definition{Name: "smaller", Signal: model.Traces, Limits: Limits{MaxItems: 2}})
	if err != nil || info.Version != 2 || info.Matched != 3 || info.Buffered != 2 || info.Capacity != 2 {
		t.Fatalf("same signal: %+v, %v", info, err)
	}
	if same, _ := m.Session("c"); same != s {
		t.Error("an update of the same signal made a new session")
	}
	if items := s.Find(Query{}).Items; items[0].Name != "3" || items[1].Name != "2" {
		t.Errorf("kept %s, %s; want the newest 3, 2", items[0].Name, items[1].Name)
	}

	info, err = m.Update("c", Definition{Signal: model.Logs})
	if err != nil || info.Version != 3 || info.Matched != 0 || info.Buffered != 0 || info.Signal != model.Logs {
		t.Fatalf("new signal: %+v, %v", info, err)
	}
	if _, err := m.Update("nope", Definition{Signal: model.Logs}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id: %v", err)
	}
	if err := m.SetPaused("nope", true); !errors.Is(err, ErrNotFound) {
		t.Errorf("pause of an unknown id: %v", err)
	}
	if err := m.SetPaused(TailID(model.Logs), true); err != nil {
		t.Fatal(err)
	}
	if tail, _ := m.Session(TailID(model.Logs)); !tail.Info().Paused {
		t.Error("the live tail is not paused")
	}
	if len(m.Definitions()) != 1 {
		t.Errorf("live tails are in the definitions: %+v", m.Definitions())
	}
}

// The definition version and the counters survive the store.
func TestPersistenceKeepsDefinition(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(10, dir)
	if _, err := m.Create(Definition{ID: "keep", Signal: model.Traces, Persist: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Update("keep", Definition{Name: "kept", Signal: model.Traces, Persist: true}); err != nil {
		t.Fatal(err)
	}
	offerTraces(m, flowReq(), spanNamed("x"), spanNamed("y"))
	if err := m.Save(); err != nil {
		t.Fatal(err)
	}
	m2 := NewManager(10, dir)
	if err := m2.Load(); err != nil {
		t.Fatal(err)
	}
	d, err := m2.Definition("keep")
	if err != nil || d.Name != "kept" || !d.Persist {
		t.Fatalf("definition %+v, %v", d, err)
	}
	s, _ := m2.Session("keep")
	if info := s.Info(); info.Matched != 2 || info.Buffered != 2 {
		t.Errorf("counters %+v", info)
	}
	// New records number after the loaded ones.
	offerTraces(m2, flowReq(), spanNamed("z"))
	if items := s.Find(Query{}).Items; items[0].Name != "z" || items[0].Seq <= items[1].Seq {
		t.Errorf("seq after load: %d then %d", items[1].Seq, items[0].Seq)
	}
}

// Offer, updates, pauses, reads and saves run at the same time (run with
// -race).
func TestConcurrentAccess(t *testing.T) {
	m := NewManager(50, t.TempDir())
	if _, err := m.Create(Definition{ID: "c", Signal: model.Traces, Persist: true}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Go(func() {
			for i := range 200 {
				offerTraces(m, flowReq(), testutil.Span(byte(w), byte(i), 0, "op", tracepb.Span_SPAN_KIND_SERVER, 1, false))
			}
		})
	}
	wg.Go(func() {
		for i := range 50 {
			_, _ = m.Update("c", Definition{Signal: model.Traces, Persist: true, Limits: Limits{MaxItems: 10 + i}})
			_ = m.SetPaused("c", i%2 == 0)
		}
	})
	wg.Go(func() {
		for range 50 {
			_ = m.List("")
			_ = m.FindTrace("00", 10)
			_ = m.Save()
		}
	})
	wg.Wait()
	s, _ := m.Session("c")
	if info := s.Info(); info.Version != 101 || info.Buffered > info.Capacity {
		t.Errorf("after the run: %+v", info)
	}
}

package capture

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func offerTraces(m *Manager, req *flow.Request, spans ...*tracepb.Span) {
	model.WalkTraces(testutil.Traces("svc", spans...), func(v *model.View) { m.Offer(v, req) })
}

func TestCaptureRingAndQuery(t *testing.T) {
	m := NewManager(10, "")
	info, err := m.Create(Definition{Name: "errors", Signal: model.Traces, Match: []Rule{{Field: "error", Value: "true"}}, Limits: Limits{MaxItems: 2}})
	if err != nil {
		t.Fatal(err)
	}
	req := flow.NewRequest(model.Traces, "grpc", "", "", 0, 4)
	offerTraces(m, req,
		testutil.Span(1, 1, 0, "a", tracepb.Span_SPAN_KIND_SERVER, 1, true),
		testutil.Span(1, 2, 0, "b", tracepb.Span_SPAN_KIND_SERVER, 1, false),
		testutil.Span(2, 3, 0, "c", tracepb.Span_SPAN_KIND_SERVER, 1, true),
		testutil.Span(3, 4, 0, "d", tracepb.Span_SPAN_KIND_SERVER, 1, true),
	)
	s, _ := m.Session(info.ID)
	got := s.Info()
	if got.Matched != 3 || got.Buffered != 2 {
		t.Fatalf("matched=%d buffered=%d, want 3 and 2", got.Matched, got.Buffered)
	}
	page := s.Find(Query{})
	if page.Items[0].Name != "d" || page.Items[1].Name != "c" {
		t.Errorf("want newest first [d c], got [%s %s]", page.Items[0].Name, page.Items[1].Name)
	}
	if p := s.Find(Query{Text: "\"c\""}); len(p.Items) != 1 {
		t.Errorf("text search: got %d items", len(p.Items))
	}
	if p := s.Find(Query{TraceID: "02020202020202020202020202020202"}); len(p.Items) != 1 {
		t.Errorf("trace search: got %d items", len(p.Items))
	}
	// Live tail got everything.
	if n := tailOf(t, m, model.Traces).Info().Buffered; n != 4 {
		t.Errorf("tail buffered %d, want 4", n)
	}
	// Backend answers show up on captured items.
	req.Set("backend", flow.Result{State: flow.StateError, Error: "nope"})
	b, err := json.Marshal(page.Items[0])
	if err != nil || !json.Valid(b) || page.Items[0].Status() != flow.StateError {
		t.Errorf("status %q, want error", page.Items[0].Status())
	}
	if p := s.Find(Query{Status: "ok"}); len(p.Items) != 0 {
		t.Errorf("status filter: got %d items", len(p.Items))
	}
}

func TestQueryTimeWindow(t *testing.T) {
	m := NewManager(10, "")
	offerTraces(m, flow.NewRequest(model.Traces, "grpc", "", "", 0, 2),
		testutil.Span(1, 1, 0, "old", tracepb.Span_SPAN_KIND_SERVER, 1, false),
		testutil.Span(1, 2, 0, "new", tracepb.Span_SPAN_KIND_SERVER, 1, false),
	)
	s := tailOf(t, m, model.Traces)
	items := s.Find(Query{}).Items
	t0 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	items[0].Captured = t0                 // new
	items[1].Captured = t0.Add(-time.Hour) // old
	cases := []struct {
		name     string
		from, to time.Time
		want     []string
	}{
		{"no limit", time.Time{}, time.Time{}, []string{"new", "old"}},
		{"from", t0.Add(-time.Minute), time.Time{}, []string{"new"}},
		{"to", time.Time{}, t0.Add(-time.Minute), []string{"old"}},
		{"inclusive", t0.Add(-time.Hour), t0.Add(-time.Hour), []string{"old"}},
		{"empty window", t0.Add(-30 * time.Minute), t0.Add(-20 * time.Minute), nil},
	}
	for _, c := range cases {
		var got []string
		for _, r := range s.Find(Query{From: c.from, To: c.to}).Items {
			got = append(got, r.Name)
		}
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestStopWhenFullAndPause(t *testing.T) {
	m := NewManager(10, "")
	info, _ := m.Create(Definition{Signal: model.Traces, Limits: Limits{MaxItems: 1, StopWhenFull: true}})
	offerTraces(m, nil, testutil.Span(1, 1, 0, "first", 0, 1, false), testutil.Span(1, 2, 0, "second", 0, 1, false))
	s, _ := m.Session(info.ID)
	if r := s.Find(Query{}).Items; len(r) != 1 || r[0].Name != "first" {
		t.Fatalf("stop_when_full should keep the first item, got %+v", r)
	}
	_ = m.Clear(info.ID)
	_ = m.SetPaused(info.ID, true)
	offerTraces(m, nil, testutil.Span(1, 3, 0, "third", 0, 1, false))
	if s.Info().Buffered != 0 || s.Info().Skipped == 0 {
		t.Error("paused capture must not keep items")
	}
}

func TestSampling(t *testing.T) {
	m := NewManager(10, "")
	// Per-request cap.
	a, _ := m.Create(Definition{ID: "cap", Signal: model.Traces, Sampling: &Sampling{MaxItemsPerRequest: 2}})
	// Rate: burst of 3, no refill within the test.
	b, _ := m.Create(Definition{ID: "rate", Signal: model.Traces, Sampling: &Sampling{PerSecond: 0.001, Burst: 3}})
	// Per key: 1 per span name.
	c, _ := m.Create(Definition{ID: "key", Signal: model.Traces, Sampling: &Sampling{Key: "name", MaxPerKey: 1}})
	// 0% of traces.
	d, _ := m.Create(Definition{ID: "none", Signal: model.Traces, Sampling: &Sampling{Mode: "trace", Percent: 0}})
	// 100% of traces.
	e, _ := m.Create(Definition{ID: "all", Signal: model.Traces, Sampling: &Sampling{Mode: "trace", Percent: 100}})
	req := flow.NewRequest(model.Traces, "grpc", "", "", 0, 5)
	offerTraces(m, req,
		testutil.Span(1, 1, 0, "x", 0, 1, false), testutil.Span(1, 2, 0, "x", 0, 1, false),
		testutil.Span(2, 3, 0, "y", 0, 1, false), testutil.Span(2, 4, 0, "y", 0, 1, false),
		testutil.Span(3, 5, 0, "z", 0, 1, false))
	want := map[string]int{a.ID: 2, b.ID: 3, c.ID: 3, d.ID: 0, e.ID: 5}
	for id, n := range want {
		s, _ := m.Session(id)
		if got := s.Info().Buffered; got != n {
			t.Errorf("%s: kept %d, want %d", id, got, n)
		}
	}
	// Trace sampling keeps whole traces.
	f, _ := m.Create(Definition{ID: "half", Signal: model.Traces, Sampling: &Sampling{Mode: "trace", Percent: 50}})
	for i := range 50 {
		offerTraces(m, nil, testutil.Span(byte(i+10), 1, 0, "p", 0, 1, false), testutil.Span(byte(i+10), 2, 1, "c", 0, 1, false))
	}
	s, _ := m.Session(f.ID)
	per := map[string]int{}
	for _, r := range s.Find(Query{Limit: 1000}).Items {
		per[r.TraceID]++
		if r.SampleRatio != 0.5 {
			t.Fatalf("sample ratio %v, want 0.5", r.SampleRatio)
		}
	}
	for id, n := range per {
		if n != 2 {
			t.Errorf("trace %s kept %d of 2 spans", id, n)
		}
	}
	if len(per) == 0 || len(per) == 50 {
		t.Errorf("50%% trace sampling kept %d of 50 traces", len(per))
	}
	if _, err := m.Create(Definition{Signal: model.Metrics, Sampling: &Sampling{Mode: "trace", Percent: 5}}); err == nil {
		t.Error("trace sampling on metrics should be refused")
	}
}

func TestPersistence(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(10, dir)
	info, _ := m.Create(Definition{ID: "keep", Signal: model.Traces, Persist: true})
	offerTraces(m, flow.NewRequest(model.Traces, "grpc", "", "", 0, 1), testutil.Span(1, 1, 0, "saved", 0, 1, false))
	if err := m.Save(); err != nil {
		t.Fatal(err)
	}
	m2 := NewManager(10, dir)
	if err := m2.Load(); err != nil {
		t.Fatal(err)
	}
	s, err := m2.Session(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	items := s.Find(Query{}).Items
	if len(items) != 1 || items[0].Name != "saved" || items[0].Status() != "none" {
		t.Fatalf("restored %+v", items)
	}
	// Restored items can still be resent.
	msg, err := BuildRequest(model.Traces, items)
	if err != nil || model.CountItems(msg) != 1 {
		t.Fatalf("BuildRequest after restore: %v, %d items", err, model.CountItems(msg))
	}
}

// Items in memory and items from the storage give the same request, also
// when both are in it.
func TestBuildRequestLiveAndStored(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(10, dir)
	info, _ := m.Create(Definition{ID: "keep", Signal: model.Traces, Persist: true})
	for i, name := range []string{"one", "two", "three"} {
		offerTraces(m, flow.NewRequest(model.Traces, "grpc", "", "", 0, 1), testutil.Span(byte(i+1), 1, 0, name, 0, 1, false))
	}
	s, _ := m.Session(info.ID)
	live := s.Find(Query{}).Items
	if err := m.Save(); err != nil {
		t.Fatal(err)
	}
	m2 := NewManager(10, dir)
	if err := m2.Load(); err != nil {
		t.Fatal(err)
	}
	s2, _ := m2.Session(info.ID)
	stored := s2.Find(Query{}).Items
	want, err := BuildRequest(model.Traces, live)
	if err != nil {
		t.Fatal(err)
	}
	for name, recs := range map[string][]*Record{"stored": stored, "mixed": {live[0], stored[1], live[2]}} {
		if got, err := BuildRequest(model.Traces, recs); err != nil || !proto.Equal(got, want) {
			t.Errorf("%s: %v, got %v, want %v", name, err, got, want)
		}
	}
}

func TestFindLimitIsClamped(t *testing.T) {
	m := NewManager(10, "")
	info, err := m.Create(Definition{Name: "all", Signal: model.Traces, Limits: Limits{MaxItems: 1500}})
	if err != nil {
		t.Fatal(err)
	}
	spans := make([]*tracepb.Span, 1200)
	for i := range spans {
		spans[i] = testutil.Span(1, byte(i%250+1), 0, "s", tracepb.Span_SPAN_KIND_SERVER, 1, false)
	}
	offerTraces(m, flow.NewRequest(model.Traces, "grpc", "", "", 0, len(spans)), spans...)
	s, _ := m.Session(info.ID)
	if n := len(s.Find(Query{Limit: 5000}).Items); n != maxPage {
		t.Errorf("limit 5000 gave %d items, want %d", n, maxPage)
	}
	if n := len(s.Find(Query{}).Items); n != 100 {
		t.Errorf("no limit gave %d items, want 100", n)
	}
}

// tailOf is the live tail of a signal.
func tailOf(tb testing.TB, m *Manager, sig model.Signal) *Session {
	tb.Helper()
	s, err := m.Session(TailID(sig))
	if err != nil {
		tb.Fatal(err)
	}
	return s
}

// Requests with the same id, from two ingestors or from before and after a
// restart, are different requests. A saved item gives the same key.
func TestRequestKey(t *testing.T) {
	at := time.Unix(100, 5)
	rec := func(id uint64, at time.Time) *Record {
		return &Record{Request: &flow.Request{ID: id, Received: at}}
	}
	a, b := rec(1, at), rec(1, at.Add(time.Millisecond))
	if a.RequestKey() == b.RequestKey() || a.RequestKey() != rec(1, at).RequestKey() {
		t.Errorf("keys %q %q", a.RequestKey(), b.RequestKey())
	}
	if k := rec(0, at).RequestKey(); k != "" {
		t.Errorf("no id: %q", k)
	}
}

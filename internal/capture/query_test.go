package capture

import (
	"fmt"
	"testing"
	"time"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// spans offers n spans named s0..s(n-1) (every third an error) and
// returns the live traces tail.
func spans(t *testing.T, n int) *Session {
	t.Helper()
	m := NewManager(n+10, "")
	list := make([]*tracepb.Span, n)
	for i := range n {
		list[i] = testutil.Span(byte(i%250+1), byte(i%250+1), 0, fmt.Sprintf("s%d", i),
			tracepb.Span_SPAN_KIND_SERVER, 1, i%3 == 0)
	}
	offerTraces(m, flow.NewRequest(model.Traces, "grpc", "", "", 0, n), list...)
	return tailOf(t, m, model.Traces)
}

func names(recs []*Record) []string {
	out := make([]string, len(recs))
	for i, r := range recs {
		out[i] = r.Name
	}
	return out
}

func TestFindPagesBothWays(t *testing.T) {
	s := spans(t, 600) // more than one scan chunk
	all := s.Find(Query{Limit: 1000}).Items
	if len(all) != 600 || all[0].Name != "s599" || all[599].Name != "s0" {
		t.Fatalf("got %d items, first %s", len(all), all[0].Name)
	}
	// Before pages down, after bounds from below: the items in between.
	p := s.Find(Query{Before: all[10].Seq, After: all[20].Seq, Limit: 5})
	if got := names(p.Items); fmt.Sprint(got) != "[s588 s587 s586 s585 s584]" {
		t.Errorf("page %v", got)
	}
	if p.NextBefore != all[15].Seq {
		t.Errorf("next_before %d, want %d", p.NextBefore, all[15].Seq)
	}
	p = s.Find(Query{Before: p.NextBefore, After: all[20].Seq, Limit: 5})
	if got := names(p.Items); fmt.Sprint(got) != "[s583 s582 s581 s580]" || p.NextBefore != 0 {
		t.Errorf("last page %v next %d", got, p.NextBefore)
	}
	// Only the new items.
	if p := s.Find(Query{After: all[2].Seq}); fmt.Sprint(names(p.Items)) != "[s599 s598]" {
		t.Errorf("after: %v", names(p.Items))
	}
}

func TestGetFindsEverySeq(t *testing.T) {
	s := spans(t, 600)
	for _, r := range s.Find(Query{Limit: 1000}).Items {
		if got := s.Get(r.Seq); got != r {
			t.Fatalf("Get(%d) = %v", r.Seq, got)
		}
	}
	if s.Get(0) != nil || s.Get(1<<62) != nil {
		t.Error("Get of a seq that is not there")
	}
}

func TestRingStaysInSeqOrder(t *testing.T) {
	m := NewManager(4, "")
	s := tailOf(t, m, model.Logs)
	// Records that come in out of seq order, more than the ring holds.
	for _, q := range []uint64{5, 3, 4, 9, 7, 8, 6} {
		s.add(&Record{Seq: q, Captured: time.Now()})
	}
	recs := s.records()
	got := make([]uint64, 0, len(recs))
	for _, r := range recs {
		got = append(got, r.Seq)
	}
	if fmt.Sprint(got) != "[9 8 7 6]" {
		t.Errorf("ring %v, want [9 8 7 6]", got)
	}
	if s.Get(7) == nil || s.Get(5) != nil {
		t.Error("Get after reordering")
	}
}

func TestFindServiceAndName(t *testing.T) {
	s := spans(t, 30)
	if p := s.Find(Query{Name: "S7"}); fmt.Sprint(names(p.Items)) != "[s7]" {
		t.Errorf("name: %v", names(p.Items))
	}
	if p := s.Find(Query{Service: "SVC", Limit: 1000}); len(p.Items) != 30 {
		t.Errorf("service: %d items", len(p.Items))
	}
	if p := s.Find(Query{Service: "other"}); len(p.Items) != 0 {
		t.Errorf("other service: %d items", len(p.Items))
	}
	// The text search finds attribute text, and again from its cache.
	for range 2 {
		if p := s.Find(Query{Text: "S12\""}); fmt.Sprint(names(p.Items)) != "[s12]" {
			t.Errorf("text: %v", names(p.Items))
		}
	}
}

func TestRate(t *testing.T) {
	s := spans(t, 30)
	s.created = time.Now().Add(-time.Hour)
	recs := s.records()
	for i, r := range recs {
		r.Captured = time.Now().Add(-time.Duration(i) * time.Second) // one per second, 30 s back
	}
	// 10 items in the 10 s window.
	if got := s.Rate(Query{}); got < 0.9 || got > 1.1 {
		t.Errorf("rate %v, want 1", got)
	}
	// The rate is of the content filters only, not of the bounds.
	if got := s.Rate(Query{Before: recs[0].Seq, To: time.Now().Add(-time.Hour)}); got < 0.9 {
		t.Errorf("rate with bounds %v", got)
	}
	if got := s.Rate(Query{Errors: true}); got < 0.3 || got > 0.5 {
		t.Errorf("error rate %v, want 0.4", got)
	}
	// A young capture counts over its own time.
	s.created = time.Now().Add(-2 * time.Second)
	if got := s.Rate(Query{}); got < 1.4 {
		t.Errorf("young capture rate %v, want 10 items over 2 s", got)
	}
}

func TestRateOfAFullBuffer(t *testing.T) {
	m := NewManager(10, "")
	s := tailOf(t, m, model.Traces)
	s.created = time.Now().Add(-time.Hour)
	// 10 items in the last 2 s: the buffer holds 2 s, not 10 s.
	for i := range 20 {
		s.add(&Record{Seq: uint64(i + 1), Captured: time.Now().Add(-time.Duration(20-i) * 200 * time.Millisecond)})
	}
	if got := s.Rate(Query{}); got < 4 {
		t.Errorf("rate %v, want about 5", got)
	}
}

func TestRowsAndGroups(t *testing.T) {
	s := spans(t, 9)
	page := s.Find(Query{Limit: 2}).Rows()
	if len(page.Items) != 2 || page.Total != 9 || page.NextBefore == 0 {
		t.Fatalf("rows %+v", page)
	}
	row := page.Items[0]
	if row.Name != "s8" || row.Status != "none" || row.Item["duration_ms"] == nil {
		t.Errorf("row %+v", row)
	}
	if _, ok := row.Item["status"].(map[string]any)["code"]; !ok {
		t.Errorf("row status %v", row.Item["status"])
	}
	if a, _ := row.Item["attributes"].(map[string]any); len(a) > rowAttrs {
		t.Errorf("row attributes %v", a)
	}
	g := s.Groups(Query{}, 3)
	if len(g.Groups) != 3 || g.More != 6 || g.Groups[0].Count != 1 || g.Groups[0].Service != "svc" ||
		g.Groups[0].Errors != 1 { // s0 is an error and sorts first
		t.Errorf("groups %+v", g)
	}
	if g := s.Groups(Query{Name: "s1"}, 0); len(g.Groups) != 1 || g.Groups[0].Rate <= 0 {
		t.Errorf("filtered groups %+v", g)
	}
}

func BenchmarkTextSearch(b *testing.B) {
	m := NewManager(10_000, "")
	list := make([]*tracepb.Span, 10_000)
	for i := range list {
		list[i] = testutil.Span(byte(i%250+1), byte(i%250+1), 0, fmt.Sprintf("s%d", i), tracepb.Span_SPAN_KIND_SERVER, 1, false)
	}
	offerTraces(m, flow.NewRequest(model.Traces, "grpc", "", "", 0, len(list)), list...)
	s := tailOf(b, m, model.Traces)
	b.ReportAllocs()
	for b.Loop() {
		s.Find(Query{Text: "no such text", Limit: 200})
	}
}

package stats

import (
	"testing"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func TestCounts(t *testing.T) {
	r := NewRegistry()
	s := r.Get(model.Traces)
	req := testutil.Traces("checkout",
		testutil.Span(1, 1, 0, "GET", tracepb.Span_SPAN_KIND_SERVER, 1, true, testutil.Str("http.route", "/a")),
		testutil.Span(1, 2, 1, "GET", tracepb.Span_SPAN_KIND_CLIENT, 1, false, testutil.Str("http.route", "/b")))
	rec := s.Begin("grpc", 123)
	model.WalkTraces(req, rec.Item)
	rec.Done()
	s.Rejected("http/json", ReasonDecode)
	d := s.Detail(10)
	if d.Requests != 1 || d.Items != 2 || d.Bytes != 123 || d.ErrorItems != 1 || d.Rejected != 1 {
		t.Errorf("summary %+v", d.Summary)
	}
	if d.Names[0].Key != "GET" || d.Names[0].Count != 2 || d.Services[0].Key != "checkout" || len(d.Types) != 2 {
		t.Errorf("breakdowns %+v %+v %+v", d.Names, d.Services, d.Types)
	}
	checkHistoryAndAttributes(t, s, d)
	s.Reset()
	if s.Summary().Items != 0 {
		t.Error("reset")
	}
}

func checkHistoryAndAttributes(t *testing.T, s *Signal, d Detail) {
	t.Helper()
	last := d.History[len(d.History)-1]
	if last.Items != 2 || last.Requests != 1 || len(d.History) != historySeconds {
		t.Errorf("history %+v", last)
	}
	a := s.Attributes()
	if a.Resource[0].Key != "service.name" || a.Item[0].Key != "http.route" || len(a.Item[0].Values) != 2 {
		t.Errorf("attributes %+v", a)
	}
}

func TestSpanDurationAndSamples(t *testing.T) {
	r := NewRegistry()
	s := r.Get(model.Traces)
	if d := s.Detail(1); d.SpanDuration != nil {
		t.Fatalf("no spans: %+v", d.SpanDuration)
	}
	spans := make([]*tracepb.Span, 0, 100)
	for i := range 100 {
		ms := 3 // 99 fast spans and one slow
		if i == 99 {
			ms = 2000
		}
		spans = append(spans, testutil.Span(1, byte(i+1), 0, "GET", tracepb.Span_SPAN_KIND_SERVER, ms, false))
	}
	rec := s.Begin("grpc", 1)
	model.WalkTraces(testutil.Traces("a", spans...), rec.Item)
	rec.Done()
	d := s.Detail(1)
	last := d.History[len(d.History)-1]
	if last.DurationP50Ms <= 2.5 || last.DurationP50Ms > 5 || last.DurationP99Ms > 5 {
		t.Errorf("second %+v", last)
	}
	if d.SpanDuration == nil || d.SpanDuration.P50Ms != last.DurationP50Ms {
		t.Errorf("window %+v", d.SpanDuration)
	}

	p := r.Get(model.Profiles)
	rec = p.Begin("grpc", 1)
	model.WalkProfiles(testutil.Profiles("a", "cpu/nanoseconds", 1,
		testutil.Stack{Frames: []string{"main"}, Value: 1},
		testutil.Stack{Frames: []string{"main", "work"}, Value: 2}), rec.Item)
	rec.Done()
	pd := p.Detail(1)
	if got := pd.History[len(pd.History)-1].Samples; got != 2 {
		t.Errorf("samples %d", got)
	}
}

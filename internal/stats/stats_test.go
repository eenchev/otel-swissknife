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

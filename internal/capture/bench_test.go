package capture

import (
	"testing"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// bigCapture is a capture of n spans, 1 in 10 with an error.
func bigCapture(b *testing.B, n int) *Session {
	b.Helper()
	m := NewManager(10, "")
	info, err := m.Create(Definition{Name: "all", Signal: model.Traces, Limits: Limits{MaxItems: n}})
	if err != nil {
		b.Fatal(err)
	}
	req := flow.NewRequest(model.Traces, "grpc", "", "", 0, 100)
	spans := make([]*tracepb.Span, 0, 100)
	for i := range n {
		spans = append(spans, testutil.Span(byte(i), byte(i>>8), 0, "op", tracepb.Span_SPAN_KIND_SERVER, 1, i%10 == 0,
			testutil.Str("http.route", "/api/orders")))
		if len(spans) == cap(spans) {
			offerTraces(m, req, spans...)
			spans = spans[:0]
		}
	}
	s, _ := m.Session(info.ID)
	return s
}

// BenchmarkFind is the item list of a big capture: the newest page, a text
// search and the errors only. Run: go test ./internal/capture -bench Find -benchmem
func BenchmarkFind(b *testing.B) {
	s := bigCapture(b, 50_000)
	for _, q := range []struct {
		name string
		q    Query
	}{
		{"newest", Query{Limit: 200}},
		{"text", Query{Limit: 200, Text: "orders"}},
		{"errors", Query{Limit: 200, Errors: true}},
	} {
		b.Run(q.name, func(b *testing.B) {
			for range b.N {
				if p := s.Find(q.q); len(p.Items) == 0 {
					b.Fatal("no items")
				}
			}
		})
	}
}

// BenchmarkOffer is the ingest hot path: one span offered to the live tail
// and to three captures, one with a filter that does not match, one that
// samples. Run: go test ./internal/capture -bench Offer -benchmem
func BenchmarkOffer(b *testing.B) {
	m := NewManager(1000, "")
	for _, spec := range []Definition{
		{Name: "all", Signal: model.Traces},
		{Name: "none", Signal: model.Traces, Match: []Rule{{Field: "service", Op: "eq", Value: "other"}}},
		{Name: "half", Signal: model.Traces, Sampling: &Sampling{Mode: "percent", Percent: 50}},
	} {
		if _, err := m.Create(spec); err != nil {
			b.Fatal(err)
		}
	}
	req := flow.NewRequest(model.Traces, "grpc", "", "", 0, 100)
	var views []*model.View
	model.WalkTraces(testutil.Traces("svc", testutil.Span(1, 2, 0, "op", tracepb.Span_SPAN_KIND_SERVER, 1, false)),
		func(v *model.View) { views = append(views, v) })
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			m.Offer(views[0], req)
		}
	})
}

// BenchmarkEncode is the encoding of one captured item for the store.
func BenchmarkEncode(b *testing.B) {
	recs := bigCapture(b, 100).Records()
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		if _, err := recs[i%len(recs)].Encode(); err != nil {
			b.Fatal(err)
		}
	}
}

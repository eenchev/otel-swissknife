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
	info, err := m.Create(Spec{Name: "all", Signal: model.Traces, Limits: Limits{MaxItems: n}})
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

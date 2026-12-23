package model_test

import (
	"testing"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// BenchmarkUnmarshal compares the fast decoder with the protobuf library,
// for a request with 500 spans.
func BenchmarkUnmarshal(b *testing.B) {
	spans := make([]*tracepb.Span, 500)
	for i := range spans {
		spans[i] = testutil.Span(byte(i), byte(i), 0, "GET /api/orders", tracepb.Span_SPAN_KIND_SERVER, 1, false,
			testutil.Str("http.route", "/api/orders"), testutil.Str("url.full", "https://shop.example.com/api/orders?page=1"),
			testutil.Str("user_agent.original", "Mozilla/5.0"), testutil.Str("http.request.method", "GET"),
			testutil.Int("http.response.status_code", 200))
	}
	raw, err := proto.Marshal(testutil.Traces("svc", spans...))
	if err != nil {
		b.Fatal(err)
	}
	for name, decode := range map[string]func([]byte, proto.Message) error{
		"fast": model.Unmarshal, "library": proto.Unmarshal,
	} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(raw)))
			for b.Loop() {
				if err := decode(raw, model.NewRequest(model.Traces)); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

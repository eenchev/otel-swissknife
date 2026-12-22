package otlpjson

import (
	"testing"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func benchRequest() *tracepb.Span {
	return testutil.Span(1, 2, 3, "GET /orders/{id}", 0, 1, false, testutil.Str("http.request.method", "GET"),
		testutil.Str("url.path", "/orders/<1>"), testutil.Str("server.address", "orders.example"))
}

func BenchmarkMarshal(b *testing.B) {
	req := testutil.Traces("svc", benchRequest())
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Marshal(req); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUnmarshal(b *testing.B) {
	data, err := Marshal(testutil.Traces("svc", benchRequest()))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := Unmarshal(data, model.NewRequest(model.Traces)); err != nil {
			b.Fatal(err)
		}
	}
}

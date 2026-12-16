package e2e

import (
	"testing"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// BenchmarkHandle measures the hot path for a 100-span request: decode is
// done by the caller; Handle counts, queues for each destination and for
// inspection. Run with: go test ./internal/e2e -bench . -benchmem
func BenchmarkHandle(b *testing.B) {
	n := start(b, "async")
	var spans []*tracepb.Span
	for i := 0; i < 100; i++ {
		spans = append(spans, testutil.Span(byte(i), byte(i), 0, "op", 0, 1, false, testutil.Str("k", "v")))
	}
	req := testutil.Traces("svc", spans...)
	raw, _ := proto.Marshal(req)
	b.SetBytes(int64(len(raw)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		msg := model.NewRequest(model.Traces)
		_ = proto.Unmarshal(raw, msg)
		n.p.Handle(model.Traces, msg, raw, pipeline.Meta{Transport: "grpc", Size: len(raw)})
	}
}

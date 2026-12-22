package receiver

import (
	"context"
	"net"
	"testing"

	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// TestPanicsAreRecovered: a panic in a request gives an error; the proxy
// does not stop.
func TestPanicsAreRecovered(t *testing.T) {
	h := safeUnary("/x/Export", func(context.Context, func(any) error) (any, error) { panic("boom") })
	if _, err := h(nil, t.Context(), nil, nil); status.Code(err) != codes.Internal {
		t.Errorf("unary: %v", err)
	}
	err := recoverStream(nil, nil, &grpc.StreamServerInfo{}, func(any, grpc.ServerStream) error { panic("boom") })
	if status.Code(err) != codes.Internal {
		t.Errorf("stream: %v", err)
	}
	if err := recoverStream(nil, nil, nil, func(any, grpc.ServerStream) error { return nil }); err != nil {
		t.Errorf("stream: %v", err)
	}
	// Receivers without a pipeline panic on each datagram.
	(&Receivers{}).datagram("jaeger-udp-compact", []byte("bad"), &net.UDPAddr{}, true)
	(&Receivers{}).handleKafka(&kafkaConsumer{topics: map[string]model.Signal{"otlp_spans": model.Traces}},
		&kgo.Record{Topic: "otlp_spans", Value: []byte("bad")}, nil)
}

// Package otlpgrpc lets the gRPC receiver and the gRPC forwarder work on
// raw protobuf bytes, so the troubleshooter forwards exactly what the client
// sent instead of a re-encoded copy.
package otlpgrpc

import (
	"fmt"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// Frame is an undecoded protobuf message.
type Frame struct{ Data []byte }

// Codec marshals *Frame as-is and proto messages normally. Its name is
// "proto" so the wire content-type stays application/grpc+proto.
type Codec struct{}

// Name implements encoding.Codec.
func (Codec) Name() string { return "proto" }

// Marshal implements encoding.Codec.
func (Codec) Marshal(v any) ([]byte, error) {
	switch m := v.(type) {
	case *Frame:
		return m.Data, nil
	case proto.Message:
		return proto.Marshal(m)
	}
	return nil, fmt.Errorf("otlpgrpc: cannot marshal %T", v)
}

// Unmarshal implements encoding.Codec.
func (Codec) Unmarshal(data []byte, v any) error {
	switch m := v.(type) {
	case *Frame:
		m.Data = append([]byte(nil), data...)
		return nil
	case proto.Message:
		return proto.Unmarshal(data, m)
	}
	return fmt.Errorf("otlpgrpc: cannot unmarshal into %T", v)
}

// Service and method names of the OTLP collector services.
var (
	services = map[model.Signal]string{
		model.Traces:   "opentelemetry.proto.collector.trace.v1.TraceService",
		model.Metrics:  "opentelemetry.proto.collector.metrics.v1.MetricsService",
		model.Logs:     "opentelemetry.proto.collector.logs.v1.LogsService",
		model.Profiles: "opentelemetry.proto.collector.profiles.v1development.ProfilesService",
	}
)

// ServiceName returns the gRPC service of a signal.
func ServiceName(s model.Signal) string { return services[s] }

// Method returns the full Export method path of a signal.
func Method(s model.Signal) string { return "/" + services[s] + "/Export" }

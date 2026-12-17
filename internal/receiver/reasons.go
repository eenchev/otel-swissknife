package receiver

import (
	"net/http"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// decodeReason is the reason of a gRPC message that could not be read:
// too large when gRPC refused its size, else decode.
func decodeReason(err error) string {
	if status.Code(err) == codes.ResourceExhausted {
		return stats.ReasonTooLarge
	}
	return stats.ReasonDecode
}

// bodyReason is the reason of an HTTP body that could not be read.
func bodyReason(code int) string {
	if code == http.StatusRequestEntityTooLarge {
		return stats.ReasonTooLarge
	}
	return stats.ReasonDecode
}

// signalOf finds the signal in an HTTP path or a gRPC method name, for
// example /v1/traces or /opentelemetry.proto.collector.logs.v1.LogsService/Export.
func signalOf(name string) (model.Signal, bool) {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "profile"):
		return model.Profiles, true
	case strings.Contains(n, "log"):
		return model.Logs, true
	case strings.Contains(n, "metric"), strings.HasSuffix(n, "/write"):
		return model.Metrics, true
	case strings.Contains(n, "trace"), strings.Contains(n, "span"):
		return model.Traces, true
	default:
		return "", false
	}
}

// denied counts a request without a valid token, when its signal is known.
func (r *Receivers) denied(transport, name string) {
	if sig, ok := signalOf(name); ok {
		r.p.Rejected(sig, transport, stats.ReasonUnauthenticated)
	}
}

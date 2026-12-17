package receiver

import (
	"errors"
	"net/http"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

func TestReasons(t *testing.T) {
	if decodeReason(status.Error(codes.ResourceExhausted, "big")) != stats.ReasonTooLarge ||
		decodeReason(errors.New("x")) != stats.ReasonDecode {
		t.Error("decodeReason")
	}
	if bodyReason(http.StatusRequestEntityTooLarge) != stats.ReasonTooLarge || bodyReason(400) != stats.ReasonDecode {
		t.Error("bodyReason")
	}
}

func TestSignalOf(t *testing.T) {
	for name, want := range map[string]model.Signal{
		"/v1/traces": model.Traces,
		"/opentelemetry.proto.collector.logs.v1.LogsService/Export": model.Logs,
		"/api/v1/write": model.Metrics,
		"/opentelemetry.proto.collector.profiles.v1development.ProfilesService/Export": model.Profiles,
		"/api/v2/spans": model.Traces,
	} {
		if got, ok := signalOf(name); !ok || got != want {
			t.Errorf("%s: %s %v", name, got, ok)
		}
	}
	if _, ok := signalOf("/healthz"); ok {
		t.Error("/healthz has a signal")
	}
}

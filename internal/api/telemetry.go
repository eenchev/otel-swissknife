package api

import (
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/selftel"
)

// exportTarget is a read-only view of an own OTLP export target. Only the
// config sets it; the UI and the API can only turn the export on or off.
type exportTarget struct {
	Endpoint string `json:"endpoint"`
	Protocol string `json:"protocol"`
}

type selfTelemetryBody struct {
	selftel.Settings
	// MetricsPath comes from the config or the flags only.
	MetricsPath string `json:"metrics_path,omitempty"`
	// LogsOTLP and MetricsOTLP are nil when the config has no target.
	LogsOTLP    *exportTarget `json:"logs_otlp,omitempty"`
	MetricsOTLP *exportTarget `json:"metrics_otlp,omitempty"`
}

func (s *Server) telemetryRoutes(h route) {
	h("GET /api/v1/self-telemetry", do("Get the log level and format and the own OTLP export settings. On Main: of "+
		"itself, or of the instance", perInstance(s, s.selfTelemetryOf, s.selfTelemetry)).withQuery("instance"))
	h("PUT /api/v1/self-telemetry", withBody[selftel.Settings](
		do("Change the log level and format, and turn the own OTLP export on or off. On Main: of itself, or of the "+
			"instance", perInstance(s, s.publishSelfTelemetry,
			autosaved(s, unmanaged(s, "telemetry", s.updateSelfTelemetry)))).withQuery("instance")))
}

func (s *Server) selfTelemetry(*http.Request) (selfTelemetryBody, error) {
	out := selfTelemetryBody{Settings: s.Telemetry.Get(), MetricsPath: s.MetricsPath}
	out.LogsOTLP = targetOf(s.Telemetry.LogsOTLP)
	out.MetricsOTLP = targetOf(s.Telemetry.MetricsOTLP)
	return out, nil
}

func targetOf(d *config.Destination) *exportTarget {
	if d == nil {
		return nil
	}
	return &exportTarget{Endpoint: d.Endpoint, Protocol: d.Protocol}
}

// updateSelfTelemetry applies new settings at once. A field that is not
// given keeps its value.
func (s *Server) updateSelfTelemetry(r *http.Request) (selfTelemetryBody, error) {
	set := s.Telemetry.Get()
	if err := decode(r, &set); err != nil {
		return selfTelemetryBody{}, err
	}
	if err := s.Telemetry.Set(set); err != nil {
		return selfTelemetryBody{}, badRequest(err)
	}
	return s.selfTelemetry(r)
}

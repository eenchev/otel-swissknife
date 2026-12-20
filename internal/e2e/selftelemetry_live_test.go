package e2e

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/selftel"
)

// The log level and the own OTLP export change at once from the API, and
// the export targets stay as the config has them.
func TestSelfTelemetryAppliesAtOnce(t *testing.T) {
	target := start(t, "primary", config.Destination{Name: "hole", Type: config.TypeBlackhole})
	dest := &config.Destination{
		Endpoint: target.grpcAddr, Protocol: "grpc", TLS: config.TLS{Insecure: true}, Timeout: config.Duration(2 * time.Second),
	}
	live, err := selftel.NewLive(config.Telemetry{
		Logs:    config.LogsTelemetry{Level: "info", OTLP: dest},
		Metrics: config.MetricsTelemetry{OTLP: dest, Interval: config.Duration(time.Hour)},
	})
	if err != nil {
		t.Fatal(err)
	}
	logger, stop, err := selftel.NewLogger(live, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	proxy := startWith(t, "primary", func(s *api.Server) { s.Telemetry = live })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go selftel.ExportMetrics(ctx, live, func() []*selftel.Family { return selftel.Collect(proxy.p, "test", "") }, "test")

	base := proxy.api.URL + "/api/v1/self-telemetry"
	var got struct {
		selftel.Settings
		LogsOTLP *struct{ Endpoint string } `json:"logs_otlp"`
	}
	getJSON(t, base, &got)
	if got.LogLevel != "info" || !got.MetricsExport || got.LogsOTLP == nil || got.LogsOTLP.Endpoint != target.grpcAddr {
		t.Fatalf("settings %+v", got)
	}
	items := func(sig model.Signal) uint64 { return target.p.Stats.Get(sig).Summary().Items }

	// A shorter interval applies at once, without waiting the hour.
	putOK(t, base, map[string]any{"metrics_interval": "1s"})
	eventuallyWithin(t, 5*time.Second, "own metrics with the new interval", func() bool { return items(model.Metrics) > 0 })

	// Debug logs go out once the level is debug.
	logger.Debug("before")
	putOK(t, base, map[string]any{"log_level": "debug"})
	logger.Debug("after")
	eventuallyWithin(t, 5*time.Second, "debug log exported", func() bool { return items(model.Logs) == 1 })

	// Export off: the log goes to the console only.
	putOK(t, base, map[string]any{"logs_export": false, "metrics_export": false})
	logger.Warn("console only")
	time.Sleep(2500 * time.Millisecond)
	if n := items(model.Logs); n != 1 {
		t.Errorf("logs exported while off: %d", n)
	}
	putOK(t, base, map[string]any{"log_format": "json"})
	getJSON(t, base, &got)
	if got.LogFormat != "json" || got.LogLevel != "debug" {
		t.Errorf("after format change %+v", got.Settings)
	}
	for _, bad := range []map[string]any{{"log_level": "loud"}, {"log_format": "xml"}, {"metrics_interval": "100ms"}, {"endpoint": "evil:4317"}} {
		if code, out := putJSON(t, base, bad); code != http.StatusBadRequest {
			t.Errorf("%v: %d %s", bad, code, out)
		}
	}
	if s := live.Get(); s.LogLevel != "debug" || s.LogsExport || s.MetricsInterval.D() != time.Second {
		t.Errorf("after bad PUTs %+v", s)
	}
}

func putOK(t *testing.T, url string, body any) {
	t.Helper()
	if code, out := putJSON(t, url, body); code != http.StatusOK {
		t.Fatalf("PUT %v: %d %s", body, code, out)
	}
}

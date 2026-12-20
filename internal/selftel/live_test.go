package selftel

import (
	"log/slog"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
)

func TestLive(t *testing.T) {
	l, err := NewLive(config.Telemetry{})
	if err != nil {
		t.Fatal(err)
	}
	if s := l.Get(); s.LogLevel != "info" || !s.LogsExport || s.MetricsInterval.D() != 30*time.Second || l.LogsOTLP != nil {
		t.Fatalf("defaults %+v", s)
	}
	if l.logsOn() || l.metricsOn() {
		t.Error("export on without a target")
	}
	want := Settings{LogLevel: "warn", MetricsExport: true, MetricsInterval: config.Duration(5 * time.Second)}
	if err := l.Set(want); err != nil {
		t.Fatal(err)
	}
	if got := l.Get(); got != want || l.Level().Level() != slog.LevelWarn {
		t.Errorf("got %+v", got)
	}
	select {
	case <-l.changed:
	default:
		t.Error("no change signal for the new interval")
	}
	var c config.Telemetry
	want.Apply(&c)
	if SettingsOf(c) != want || !c.Logs.OTLPDisabled {
		t.Errorf("apply %+v", c)
	}
	for _, bad := range []Settings{{LogLevel: "loud"}, {MetricsInterval: config.Duration(2 * time.Hour)}} {
		if l.Set(bad) == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	d := &config.Destination{Endpoint: "c:4317"}
	l, _ = NewLive(config.Telemetry{Logs: config.LogsTelemetry{OTLP: d, OTLPDisabled: true}, Metrics: config.MetricsTelemetry{OTLP: d}})
	if l.logsOn() || !l.metricsOn() {
		t.Error("switches")
	}
}

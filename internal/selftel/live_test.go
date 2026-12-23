package selftel

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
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
	want := Settings{LogLevel: "warn", LogFormat: "json", MetricsExport: true, MetricsInterval: config.Duration(5 * time.Second)}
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
	c := config.Telemetry{Logs: config.LogsTelemetry{OTLP: &config.Destination{}}}
	want.Apply(&c)
	if SettingsOf(c) != want || !c.Logs.OTLP.Disabled {
		t.Errorf("apply %+v", c)
	}
	for _, bad := range []Settings{{LogLevel: "loud"}, {LogFormat: "xml"}, {MetricsInterval: config.Duration(2 * time.Hour)}} {
		if l.Set(bad) == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	d := &config.Destination{Endpoint: "c:4317"}
	off := &config.Destination{Endpoint: "c:4317", Disabled: true}
	l, _ = NewLive(config.Telemetry{Logs: config.LogsTelemetry{OTLP: off}, Metrics: config.MetricsTelemetry{OTLP: d}})
	if l.logsOn() || !l.metricsOn() {
		t.Error("switches")
	}
}

// The console format switches at once, also for loggers made before.
func TestConsoleFormat(t *testing.T) {
	l, _ := NewLive(config.Telemetry{})
	var buf bytes.Buffer
	opts := &slog.HandlerOptions{Level: l.Level()}
	log := slog.New(&consoleHandler{text: slog.NewTextHandler(&buf, opts), json: slog.NewJSONHandler(&buf, opts), live: l}).
		With("k", "v").WithGroup("g")
	log.Info("one", "a", 1)
	if err := l.Set(Settings{LogFormat: "JSON"}); err != nil {
		t.Fatal(err)
	}
	log.Info("two", "a", 2)
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "msg=one k=v g.a=1") ||
		!strings.Contains(lines[1], `"msg":"two","k":"v","g":{"a":2}`) {
		t.Errorf("got:\n%s", buf.String())
	}
	if l.Get().LogFormat != "json" || !log.Handler().Enabled(context.Background(), slog.LevelInfo) {
		t.Error("format or level")
	}
	if _, _, err := NewLogger(l, "test"); err != nil {
		t.Error(err)
	}
}

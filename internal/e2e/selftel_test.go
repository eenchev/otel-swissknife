package e2e

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/selftel"
)

// Own logs exported to a proxy are counted there but never forwarded or
// captured, so pointing the export at the proxy itself cannot loop.
func TestSelfTelemetryNoLoop(t *testing.T) {
	backend := start(t, "async")
	proxy := start(t, "primary", grpcDest("b", backend.grpcAddr))
	target := &config.Destination{Endpoint: proxy.grpcAddr, Protocol: "grpc", TLS: config.TLS{Insecure: true}, Timeout: config.Duration(2 * time.Second)}
	live, err := selftel.NewLive(config.Telemetry{Logs: config.LogsTelemetry{Level: "info", Format: "json", OTLP: target}})
	if err != nil {
		t.Fatal(err)
	}
	logger, stop, err := selftel.NewLogger(live, "test")
	if err != nil {
		t.Fatal(err)
	}
	logger.Info("hello", "k", "v")
	logger.Debug("not exported: below level")
	stop()
	eventually(t, "own log at the proxy", func() bool { return proxy.p.Stats.Get(model.Logs).Summary().Items == 1 })
	if n := tailOf(t, proxy.p.Captures, model.Logs).Info().Buffered; n != 0 {
		t.Errorf("own logs captured: %d", n)
	}
	time.Sleep(100 * time.Millisecond)
	if n := backend.p.Stats.Get(model.Logs).Summary().Items; n != 0 {
		t.Errorf("own logs forwarded to the backend: %d", n)
	}

	// Own metrics over OTLP.
	fams := selfFamilies(proxy.p)
	req := selftel.ToOTLP(fams, time.Now().Add(-time.Minute), time.Now(), "test", nil)
	names := map[string]bool{}
	for _, m := range req.ResourceMetrics[0].ScopeMetrics[0].Metrics {
		names[m.Name] = true
	}
	if !names["otel.swissknife.received.items"] || !names["otel.swissknife.destination.queue.depth"] {
		t.Errorf("OTLP metric names: %v", names)
	}
	var sb strings.Builder
	selftel.WritePrometheus(&sb, fams)
	if !strings.Contains(sb.String(), `otel_swissknife_build_info{version="test",revision="abc"} 1`) {
		t.Errorf("prometheus:\n%s", sb.String())
	}
	if _, err := selftel.NewLive(config.Telemetry{Logs: config.LogsTelemetry{Level: "loud"}}); err == nil {
		t.Error("bad level accepted")
	}
	_ = slog.LevelInfo
}

func selfFamilies(p *pipeline.Pipeline) []*selftel.Family {
	return append(selftel.ProcessFamilies(p, "test", "abc"),
		selftel.TrafficFamilies([]selftel.Traffic{selftel.LocalTraffic(p)})...)
}

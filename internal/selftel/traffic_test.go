package selftel

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/opstat"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// ingestor is the traffic of an ingestor with n items and one destination.
func ingestor(id string, start time.Time, n uint64) Traffic {
	h := forwarder.Histogram{Bounds: []float64{1}, Counts: []uint64{n, 0}, Count: n}
	return Traffic{
		Instance: id, Start: start, Signals: map[model.Signal]stats.Summary{model.Traces: {Items: n}},
		Destinations: []forwarder.Status{{
			Config: config.Destination{Name: "b"}, SentItems: n,
			Histograms: &forwarder.DestHistograms{Latency: h, Payload: h, Batch: h},
		}},
	}
}

// Main has one family for all processes, with the process in the label
// instance_id, and the start of each process in OTLP.
func TestTrafficOfProcesses(t *testing.T) {
	t0 := time.Unix(100, 0)
	fams := TrafficFamilies([]Traffic{
		ingestor("ing-1", t0, 3), ingestor("ing-2", t0.Add(time.Hour), 4),
		{Instance: "an-1", Start: t0, Findings: pipeline.Totals{model.Logs: {PII: map[string]uint64{"email": 2}}}},
	})
	var b strings.Builder
	WritePrometheus(&b, fams)
	text := b.String()
	for _, want := range []string{
		`otel_swissknife_received_items_total{instance_id="ing-1",signal="traces"} 3`,
		`otel_swissknife_received_items_total{instance_id="ing-2",signal="traces"} 4`,
		`otel_swissknife_destination_sent_items_total{instance_id="ing-2",destination="b",protocol=""} 4`,
		`otel_swissknife_destination_send_latency_seconds_count{instance_id="ing-1",destination="b",protocol=""} 3`,
		`otel_swissknife_pii_findings_total{instance_id="an-1",signal="logs",kind="email"} 2`,
	} {
		if !strings.Contains(text, want+"\n") {
			t.Errorf("no line %s", want)
		}
	}
	if n := strings.Count(text, "# TYPE otel_swissknife_received_items_total"); n != 1 {
		t.Errorf("%d type lines of one family", n)
	}
	req := ToOTLP(fams, time.Unix(1, 0), time.Unix(9999, 0), "v", &Process{Role: "main", Instance: "m-1"})
	rm := req.ResourceMetrics[0]
	if !slices.ContainsFunc(rm.Resource.Attributes, func(a *commonpb.KeyValue) bool {
		return a.Key == "service.instance.id" && a.Value.GetStringValue() == "m-1"
	}) {
		t.Errorf("resource %v", rm.Resource)
	}
	for _, m := range rm.ScopeMetrics[0].Metrics {
		var starts []uint64
		switch m.Name {
		case "otel.swissknife.received.items":
			for _, dp := range m.Data.(*metricspb.Metric_Sum).Sum.DataPoints {
				starts = append(starts, dp.StartTimeUnixNano)
			}
		case "otel.swissknife.destination.send.latency.seconds":
			for _, dp := range m.Data.(*metricspb.Metric_Histogram).Histogram.DataPoints {
				starts = append(starts, dp.StartTimeUnixNano)
			}
		default:
			continue
		}
		if uint64(t0.UnixNano()) != starts[0] || uint64(t0.Add(time.Hour).UnixNano()) != starts[len(starts)-1] {
			t.Errorf("%s: starts %v", m.Name, starts)
		}
	}
}

func TestOperationFamilies(t *testing.T) {
	op := rand.Text() // the counters are of the whole process
	opstat.Storage.Observe(time.Millisecond, op, "ok")
	opstat.Storage.Observe(time.Hour, op, "error")
	for _, f := range StorageFamilies() {
		if GroupOf(f.Name) != "shared_storage" {
			t.Errorf("%s: group %s", f.Name, GroupOf(f.Name))
		}
		for _, h := range f.Hists {
			if h.Labels[1] == op && (h.Count != 2 || h.Counts[0] != 1 || h.Counts[len(h.Counts)-1] != 1) {
				t.Errorf("the durations of both results are not one histogram: %+v", h)
			}
		}
	}
	_ = opstat.Task(t.Context(), "test-task", func() error { return nil })
	var last float64
	for _, f := range ControlFamilies() {
		if GroupOf(f.Name) != "control_plane" {
			t.Errorf("%s: group %s", f.Name, GroupOf(f.Name))
		}
		if f.Name == "otel_swissknife_control_task_last_success_timestamp_seconds" {
			last = f.Samples[0].Value
		}
	}
	if d := time.Since(time.UnixMilli(int64(last * 1000))); d < -time.Second || d > time.Minute {
		t.Errorf("last success %v ago", d)
	}
}

// Each log line of a distributed process has its role and instance, in
// both formats.
func TestLogsNameTheProcess(t *testing.T) {
	live, err := NewLive(config.Telemetry{Logs: config.LogsTelemetry{Format: "json"}})
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	log := slog.New(newConsole(live, &b))
	log.Info("before")
	live.Identify(Process{Role: "ingestor", Instance: "ing-1"})
	log.With("a", 1).Info("after")
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	var l map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &l); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(lines[0], "process_role") || l["process_role"] != "ingestor" || l["process_instance"] != "ing-1" || l["a"] != 1.0 {
		t.Errorf("lines %q", lines)
	}
	if err := live.Set(Settings{LogFormat: "text"}); err != nil {
		t.Fatal(err)
	}
	b.Reset()
	log.Info("text")
	if !strings.Contains(b.String(), "process_role=ingestor process_instance=ing-1") {
		t.Errorf("text line %q", b.String())
	}
}

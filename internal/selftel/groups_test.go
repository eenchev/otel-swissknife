package selftel

import (
	"testing"

	"github.com/eenchev/otel-swissknife/internal/analyzer"
	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/config"
)

func TestGroupOf(t *testing.T) {
	for name, want := range map[string]string{
		"go_goroutines":                                "runtime",
		"process_cpu_seconds_total":                    "runtime",
		"otel_swissknife_destination_batch_items":      "destination_histograms",
		"otel_swissknife_destination_sent_items_total": "destinations",
		"otel_swissknife_processor_items_total":        "transforms",
		"otel_swissknife_tail_sampling_traces_total":   "sampling",
		"otel_swissknife_received_items_total":         "received",
		"otel_swissknife_rejected_requests_total":      "received",
		"otel_swissknife_capture_store_saves_total":    "persistence",
		"otel_swissknife_capture_matched_total":        "captures",
		"otel_swissknife_control_tasks_total":          "control_plane",
		"otel_swissknife_inspection_dropped_total":     config.GroupCore,
	} {
		if got := GroupOf(name); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

func TestGroupsFilter(t *testing.T) {
	var none *Groups
	if len(none.Get().Groups) != 0 {
		t.Error("a nil Groups is not the default")
	}
	g := NewGroups(config.SelfMetrics{})
	if err := g.Set(config.SelfMetrics{Groups: map[string]bool{"nope": true}}); err == nil {
		t.Error("unknown group taken")
	}
	if err := g.Set(config.SelfMetrics{Groups: map[string]bool{"runtime": false}}); err != nil {
		t.Fatal(err)
	}
	fams := []*Family{
		{Name: "go_goroutines"}, {Name: "otel_swissknife_build_info"}, {Name: "otel_swissknife_ingest_wait_seconds_total"},
	}
	got := Filter(fams, config.RoleStandalone, g.Get())
	if len(got) != 1 || got[0].Name != "otel_swissknife_build_info" {
		t.Errorf("filter %v", got)
	}
}

func TestRuntimeFamilies(t *testing.T) {
	seen := map[string]bool{}
	for _, f := range runtimeFamilies() {
		seen[f.Name] = true
		if GroupOf(f.Name) != "runtime" {
			t.Errorf("%s not in the runtime group", f.Name)
		}
	}
	for _, n := range []string{"go_goroutines", "go_gc_cycles_total", "process_start_time_seconds"} {
		if !seen[n] {
			t.Errorf("%s missing", n)
		}
	}
}

func TestIngestFamilies(t *testing.T) {
	if IngestFamilies(nil) != nil {
		t.Error("families without a writer")
	}
	w := &archive.WriterStats{}
	w.Segments.Add(2)
	got := map[string]float64{}
	for _, f := range IngestFamilies(w) {
		if GroupOf(f.Name) != "ingest" {
			t.Errorf("%s is not in the ingest group", f.Name)
		}
		for _, s := range f.Samples {
			got[f.Name] += s.Value
		}
	}
	if got["otel_swissknife_ingest_archive_segments_total"] != 2 {
		t.Errorf("segments %v", got)
	}
	if r := RoleFamily("ingestor"); GroupOf(r.Name) != "core" || len(r.Samples) != 1 {
		t.Errorf("role family %+v", r)
	}
}

func TestAnalyzerFamilies(t *testing.T) {
	if AnalyzerFamilies(nil) != nil {
		t.Error("families without an analyzer")
	}
	s := &analyzer.Stats{}
	s.Events.Add(3)
	s.Leases.Store(2)
	got := map[string]float64{}
	for _, f := range AnalyzerFamilies(s) {
		if GroupOf(f.Name) != "analyzer" {
			t.Errorf("%s is not in the analyzer group", f.Name)
		}
		for _, x := range f.Samples {
			got[f.Name] += x.Value
		}
	}
	if got["otel_swissknife_analyzer_events_total"] != 3 || got["otel_swissknife_analyzer_leases"] != 2 {
		t.Errorf("families %v", got)
	}
}

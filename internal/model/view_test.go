package model_test

import (
	"testing"

	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func TestBuildRequestMetrics(t *testing.T) {
	req := testutil.Gauge("svc", "cpu", 3)
	var vs []*model.View
	model.WalkMetrics(req, func(v *model.View) { vs = append(vs, v) })
	if len(vs) != 3 || vs[2].Type != "gauge" || vs[2].Name != "cpu" {
		t.Fatalf("views %+v", vs)
	}
	out := model.BuildRequest(model.Metrics, []*model.View{vs[0], vs[2]}).(interface {
		GetResourceMetrics() []*metricspb.ResourceMetrics
	})
	rm := out.GetResourceMetrics()
	if len(rm) != 1 || len(rm[0].ScopeMetrics[0].Metrics) != 1 {
		t.Fatalf("grouping: %v", rm)
	}
	dps := rm[0].ScopeMetrics[0].Metrics[0].GetGauge().GetDataPoints()
	if len(dps) != 2 || dps[1].GetAsDouble() != 2 {
		t.Errorf("data points %v", dps)
	}
	// The original is untouched.
	if len(req.ResourceMetrics[0].ScopeMetrics[0].Metrics[0].GetGauge().DataPoints) != 3 {
		t.Error("BuildRequest changed the original")
	}
	if item := vs[1].Item(); item["value"] != 1.0 || item["metric"] != "cpu" {
		t.Errorf("item %v", item)
	}
}

func TestSeverityClass(t *testing.T) {
	for n, want := range map[int32]string{0: "unspecified", 1: "trace", 5: "debug", 9: "info", 13: "warn", 17: "error", 21: "fatal", 24: "fatal"} {
		if got := model.SeverityClass(logsSev(n)); got != want {
			t.Errorf("%d: %s, want %s", n, got, want)
		}
	}
}

func logsSev(n int32) logspb.SeverityNumber { return logspb.SeverityNumber(n) }

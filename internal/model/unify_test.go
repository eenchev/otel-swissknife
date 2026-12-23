package model_test

import (
	"testing"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// Points of equal metrics from different requests go into one metric;
// another resource or metric name stays apart.
func TestUnify(t *testing.T) {
	var vs []*model.View
	for _, r := range []*colmetricspb.ExportMetricsServiceRequest{
		testutil.Gauge("a", "cpu", 1), testutil.Gauge("b", "cpu", 1), testutil.Gauge("a", "cpu", 2), testutil.Gauge("a", "mem", 1),
	} {
		model.WalkMetrics(r, func(v *model.View) { vs = append(vs, v) })
	}
	before := vs[2].Resource
	req, _ := model.BuildRequest(model.Metrics, model.Unify(vs)).(*colmetricspb.ExportMetricsServiceRequest)
	if len(req.GetResourceMetrics()) != 2 || model.CountItems(req) != 5 {
		t.Fatalf("got %v", req)
	}
	ms := req.GetResourceMetrics()[0].GetScopeMetrics()[0].GetMetrics()
	if len(ms) != 2 || len(ms[0].GetGauge().GetDataPoints()) != 3 {
		t.Errorf("service a: %v", ms)
	}
	if vs[2].Resource != before {
		t.Error("Unify changed the given views")
	}
}

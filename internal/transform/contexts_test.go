package transform

import (
	"testing"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// Every metric type, one data point each.
func allMetricTypes() *colmetricspb.ExportMetricsServiceRequest {
	attrs := []*commonpb.KeyValue{testutil.Str("k", "v")}
	return &colmetricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{
		Resource: testutil.Resource("db"),
		ScopeMetrics: []*metricspb.ScopeMetrics{{Scope: &commonpb.InstrumentationScope{Name: "s"}, Metrics: []*metricspb.Metric{
			{Name: "g", Data: &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{
				DataPoints: []*metricspb.NumberDataPoint{{Attributes: attrs}},
			}}},
			{Name: "s", Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
				DataPoints: []*metricspb.NumberDataPoint{{Attributes: attrs}},
			}}},
			{Name: "h", Data: &metricspb.Metric_Histogram{Histogram: &metricspb.Histogram{
				DataPoints: []*metricspb.HistogramDataPoint{{Attributes: attrs}},
			}}},
			{Name: "e", Data: &metricspb.Metric_ExponentialHistogram{ExponentialHistogram: &metricspb.ExponentialHistogram{
				DataPoints: []*metricspb.ExponentialHistogramDataPoint{{Attributes: attrs}},
			}}},
			{Name: "y", Data: &metricspb.Metric_Summary{Summary: &metricspb.Summary{
				DataPoints: []*metricspb.SummaryDataPoint{{Attributes: attrs}},
			}}},
		}}},
	}}}
}

func tracesWithEvent() proto.Message {
	sp := testutil.Span(1, 1, 0, "GET", tracepb.Span_SPAN_KIND_SERVER, 1, false)
	sp.Events = []*tracepb.Span_Event{{Name: "retry"}, {Name: "done"}}
	return testutil.Traces("web", sp)
}

// Each context's filter drops what it matches and its transform changes
// what it reaches; n is the items left after the filter.
func TestContexts(t *testing.T) {
	logs := testutil.Logs("api", logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "a", "b")
	for _, tc := range []struct {
		sig, ctx, cond, stmt string
		in                   proto.Message
		n                    int
	}{
		{"traces", "resource", `resource.attributes["service.name"] == "web"`, `set(resource.attributes["x"], 1)`, tracesWithEvent(), 0},
		{"traces", "scope", `scope.name == "other"`, `set(scope.name, "x")`, tracesWithEvent(), 1},
		{"traces", "spanevent", `spanevent.name == "retry"`, `set(spanevent.name, "x")`, tracesWithEvent(), 1},
		{"metrics", "resource", `resource.attributes["service.name"] == "db"`, `set(resource.attributes["x"], 1)`, allMetricTypes(), 0},
		{"metrics", "scope", `scope.name == "s"`, `set(scope.name, "x")`, allMetricTypes(), 0},
		{"metrics", "metric", `metric.name == "h"`, `set(metric.unit, "s")`, allMetricTypes(), 4},
		{"metrics", "datapoint", `datapoint.attributes["k"] == "v"`, `set(datapoint.attributes["x"], 1)`, allMetricTypes(), 0},
		{"logs", "resource", `resource.attributes["service.name"] == "api"`, `set(resource.attributes["x"], 1)`, logs, 0},
		{"logs", "scope", `scope.name == "other"`, `set(scope.name, "x")`, logs, 2},
	} {
		sig := model.Signal(tc.sig)
		f, err := Compile([]config.Processor{{Type: Filter, Signal: tc.sig, Context: tc.ctx, Conditions: []string{tc.cond}}})
		if err != nil {
			t.Fatalf("%s/%s: %v", tc.sig, tc.ctx, err)
		}
		out, _, err := f.Apply(sig, tc.in, nil)
		if got := model.CountItems(out); err != nil || got != tc.n {
			t.Errorf("%s/%s filter: %d items, want %d (%v)", tc.sig, tc.ctx, got, tc.n, err)
		}
		tr, err := Compile([]config.Processor{{Type: Transform, Signal: tc.sig, Context: tc.ctx, Statements: []string{tc.stmt}}})
		if err != nil {
			t.Fatalf("%s/%s: %v", tc.sig, tc.ctx, err)
		}
		if _, _, err := tr.Apply(sig, tc.in, nil); err != nil || tr.Status()[0].Items == 0 {
			t.Errorf("%s/%s transform: %v %+v", tc.sig, tc.ctx, err, tr.Status())
		}
	}
}

func TestBadInput(t *testing.T) {
	ch, err := Compile([]config.Processor{{Type: Filter, Signal: "logs", Conditions: []string{"false"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ch.Apply(model.Logs, nil, []byte{0xff}); err == nil {
		t.Error("bad protobuf accepted")
	}
	var none *Chain
	if none.Active(model.Logs) || none.Config() != nil || len(none.Status()) != 0 {
		t.Error("nil chain")
	}
}

package model_test

import (
	"testing"

	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func number(n int64) *metricspb.NumberDataPoint {
	return &metricspb.NumberDataPoint{TimeUnixNano: 1, Value: &metricspb.NumberDataPoint_AsInt{AsInt: n}}
}

func rawRequests() map[model.Signal]proto.Message {
	res := func(name string) *resourcepb.Resource {
		return &resourcepb.Resource{Attributes: []*commonpb.KeyValue{testutil.Str("service.name", name)}}
	}
	scope := func(name string) *commonpb.InstrumentationScope {
		return &commonpb.InstrumentationScope{Name: name, Version: "1"}
	}
	span := func(n byte) *tracepb.Span {
		return testutil.Span(n, n, 0, "op", tracepb.Span_SPAN_KIND_SERVER, 1, false)
	}
	log := func(s string) *logspb.LogRecord { return &logspb.LogRecord{SeverityText: s} }
	metrics := []*metricspb.Metric{
		{Name: "g", Unit: "s", Data: &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{
			DataPoints: []*metricspb.NumberDataPoint{number(1), number(2)},
		}}},
		{Name: "none"},
		{Name: "c", Description: "d", Metadata: []*commonpb.KeyValue{testutil.Str("a", "b")}, Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
			DataPoints: []*metricspb.NumberDataPoint{number(3)}, IsMonotonic: true, AggregationTemporality: 2,
		}}},
		{Name: "h", Data: &metricspb.Metric_Histogram{Histogram: &metricspb.Histogram{
			DataPoints: []*metricspb.HistogramDataPoint{{Count: 1}}, AggregationTemporality: 1,
		}}},
		{Name: "e", Data: &metricspb.Metric_ExponentialHistogram{ExponentialHistogram: &metricspb.ExponentialHistogram{
			DataPoints: []*metricspb.ExponentialHistogramDataPoint{{Count: 1}, {}}, AggregationTemporality: 1,
		}}},
		{Name: "s", Data: &metricspb.Metric_Summary{Summary: &metricspb.Summary{DataPoints: []*metricspb.SummaryDataPoint{{Count: 4}}}}},
	}
	return map[model.Signal]proto.Message{
		model.Traces: &coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{
			{Resource: res("a"), ScopeSpans: []*tracepb.ScopeSpans{
				{Scope: scope("x"), Spans: []*tracepb.Span{span(1), span(2)}}, {}, {Spans: []*tracepb.Span{span(3)}},
			}},
			{ScopeSpans: []*tracepb.ScopeSpans{{Scope: scope("y"), Spans: []*tracepb.Span{{}}}}},
		}},
		model.Logs: &collogspb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{
			{Resource: res("a"), ScopeLogs: []*logspb.ScopeLogs{{Scope: scope("x"), LogRecords: []*logspb.LogRecord{log("a"), log("b")}}}},
		}},
		model.Metrics: &colmetricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{
			{Resource: res("a"), ScopeMetrics: []*metricspb.ScopeMetrics{{Scope: scope("x"), Metrics: metrics}}},
		}},
		model.Profiles: testutil.Profiles("svc", "cpu", 1, testutil.Stack{Frames: []string{"a"}, Value: 3}),
	}
}

// eachItem compares the items cut from b with the items encoded again.
func eachItem(t *testing.T, sig model.Signal, b []byte) {
	t.Helper()
	msg := model.NewRequest(sig)
	if err := proto.Unmarshal(b, msg); err != nil {
		t.Fatal(err)
	}
	n := 0
	model.Scan(msg, model.NewRaw(msg, b), func(v *model.View) {
		n++
		got := model.NewRequest(sig)
		cut, err := v.Marshal()
		if err == nil {
			err = proto.Unmarshal(cut, got)
		}
		if want := model.BuildRequest(sig, []*model.View{v}); err != nil || !proto.Equal(got, want) {
			t.Errorf("%s item %d:\n%v, want\n%v, %v", sig, n, got, want, err)
		}
	})
	if n == 0 || n != model.CountItems(msg) {
		t.Errorf("%s: %d items", sig, n)
	}
}

func TestRawItems(t *testing.T) {
	for sig, msg := range rawRequests() {
		b, err := proto.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		eachItem(t, sig, b)
	}
}

// A metric whose data comes in two parts merges them: its points are
// encoded again.
func TestRawSplitMetric(t *testing.T) {
	sum := func(s *metricspb.Sum) []byte {
		b, err := proto.Marshal(&metricspb.Metric{Data: &metricspb.Metric_Sum{Sum: s}})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := append(sum(&metricspb.Sum{IsMonotonic: true}), sum(&metricspb.Sum{DataPoints: []*metricspb.NumberDataPoint{number(1)}})...)
	for _, num := range []protowire.Number{2, 2, 1} {
		b = protowire.AppendBytes(protowire.AppendTag(nil, num, protowire.BytesType), b)
	}
	eachItem(t, model.Metrics, b)
}

func FuzzRaw(f *testing.F) {
	for sig, msg := range rawRequests() {
		b, _ := proto.Marshal(msg)
		f.Add(string(sig), b)
	}
	f.Fuzz(func(t *testing.T, s string, b []byte) {
		sig, err := model.ParseSignal(s)
		if err != nil || sig == model.Profiles {
			return
		}
		msg := model.NewRequest(sig)
		if proto.Unmarshal(b, msg) != nil {
			return
		}
		model.Scan(msg, model.NewRaw(msg, b), func(v *model.View) {
			cut, err := v.Marshal()
			if err != nil {
				t.Fatal(err)
			}
			got := model.NewRequest(sig)
			if err := proto.Unmarshal(cut, got); err != nil || model.CountItems(got) != 1 {
				t.Fatalf("%d items, %v", model.CountItems(got), err)
			}
			model.Walk(got, func(g *model.View) {
				if g.Name != v.Name || g.Timestamp() != v.Timestamp() || len(g.Attrs) != len(v.Attrs) {
					t.Fatalf("%v, want %v", g.Item(), v.Item())
				}
			})
		})
	})
}

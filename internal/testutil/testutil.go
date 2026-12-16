// Package testutil builds small OTLP requests for tests.
package testutil

import (
	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/numutil"
)

// Str makes a string attribute.
func Str(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

// Int makes an int attribute.
func Int(k string, v int64) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: v}}}
}

// Resource makes a resource with service.name.
func Resource(service string) *resourcepb.Resource {
	return &resourcepb.Resource{Attributes: []*commonpb.KeyValue{Str("service.name", service)}}
}

// Span is a shorthand for a span.
func Span(
	traceID, spanID, parent byte, name string, kind tracepb.Span_SpanKind, durMs int, errStatus bool,
	attrs ...*commonpb.KeyValue,
) *tracepb.Span {
	sp := &tracepb.Span{
		TraceId: bytesOf(traceID, 16), SpanId: bytesOf(spanID, 8), Name: name, Kind: kind,
		StartTimeUnixNano: 1_700_000_000_000_000_000,
		EndTimeUnixNano:   1_700_000_000_000_000_000 + numutil.U64(int64(durMs))*1_000_000,
		Attributes:        attrs,
	}
	if parent != 0 {
		sp.ParentSpanId = bytesOf(parent, 8)
	}
	if errStatus {
		sp.Status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR, Message: "boom"}
	}
	return sp
}

func bytesOf(b byte, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}

// Traces wraps spans of one service in a request.
func Traces(service string, spans ...*tracepb.Span) *coltracepb.ExportTraceServiceRequest {
	return &coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{
		Resource:   Resource(service),
		ScopeSpans: []*tracepb.ScopeSpans{{Scope: &commonpb.InstrumentationScope{Name: "test"}, Spans: spans}},
	}}}
}

// Gauge makes a metrics request with one gauge of n data points (value i,
// attribute idx=i).
func Gauge(service, name string, n int) *colmetricspb.ExportMetricsServiceRequest {
	dps := make([]*metricspb.NumberDataPoint, 0, n)
	for i := range n {
		dps = append(dps, &metricspb.NumberDataPoint{
			TimeUnixNano: 1_700_000_000_000_000_000,
			Attributes:   []*commonpb.KeyValue{Int("idx", int64(i))},
			Value:        &metricspb.NumberDataPoint_AsDouble{AsDouble: float64(i)},
		})
	}
	return &colmetricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{
		Resource: Resource(service),
		ScopeMetrics: []*metricspb.ScopeMetrics{{Metrics: []*metricspb.Metric{{
			Name: name, Unit: "1",
			Data: &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{DataPoints: dps}},
		}}}},
	}}}
}

// Logs makes a logs request with one record per body.
func Logs(service string, sev logspb.SeverityNumber, bodies ...string) *collogspb.ExportLogsServiceRequest {
	recs := make([]*logspb.LogRecord, 0, len(bodies))
	for _, b := range bodies {
		recs = append(recs, &logspb.LogRecord{
			TimeUnixNano: 1_700_000_000_000_000_000, SeverityNumber: sev,
			Body: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: b}},
		})
	}
	return &collogspb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{
		Resource: Resource(service), ScopeLogs: []*logspb.ScopeLogs{{LogRecords: recs}},
	}}}
}

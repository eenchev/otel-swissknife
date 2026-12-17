package kafkaotlp

import (
	"testing"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func TestOptions(t *testing.T) {
	for _, m := range []string{"PLAIN", "SCRAM-SHA-256", "SCRAM-SHA-512"} {
		c := &config.Kafka{Brokers: []string{"b:9092"}, ClientID: "me", TLS: &config.TLS{}, SASL: &config.KafkaSASL{Mechanism: m}}
		opts, err := Options(c)
		if err != nil || len(opts) != 4 {
			t.Errorf("%s: %d options, %v", m, len(opts), err)
		}
	}
	if _, err := Options(&config.Kafka{Brokers: []string{"b"}, TLS: &config.TLS{CAFile: "/no/such/file"}}); err == nil {
		t.Error("missing CA file accepted")
	}
}

func TestCodec(t *testing.T) {
	for _, enc := range []string{config.EncodingProto, config.EncodingJSON} {
		for _, sig := range model.AllSignals {
			msg := model.NewRequest(sig)
			b, err := Encode(enc, msg, nil)
			if err != nil {
				t.Fatal(err)
			}
			got, err := Decode(enc, sig, b)
			if err != nil || !proto.Equal(got, msg) {
				t.Errorf("%s %s: %v", enc, sig, err)
			}
		}
	}
	if b, _ := Encode(config.EncodingProto, nil, []byte("raw")); string(b) != "raw" {
		t.Error("raw bytes not used")
	}
	if _, err := Decode(config.EncodingJSON, model.Traces, []byte("{")); err == nil {
		t.Error("bad JSON accepted")
	}
}

func TestDetect(t *testing.T) {
	str := func(s string) *commonpb.AnyValue {
		return &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: s}}
	}
	attrs := []*commonpb.KeyValue{{Key: "service.name", Value: str("svc")}}
	res := &resourcepb.Resource{Attributes: attrs}
	reqs := map[model.Signal]proto.Message{
		model.Traces: &coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{
			Resource: res, ScopeSpans: []*tracepb.ScopeSpans{{Spans: []*tracepb.Span{{
				TraceId: make([]byte, 16), SpanId: make([]byte, 8), Name: "GET /", StartTimeUnixNano: 1, EndTimeUnixNano: 2,
			}}}},
		}}},
		model.Metrics: &colmetricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{
			Resource: res, ScopeMetrics: []*metricspb.ScopeMetrics{{Metrics: []*metricspb.Metric{{
				Name: "abcdefghijklmnop", Data: &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{DataPoints: []*metricspb.NumberDataPoint{{
					TimeUnixNano: 1, Value: &metricspb.NumberDataPoint_AsInt{AsInt: 3},
				}}}},
			}}}},
		}}},
		model.Logs: &collogspb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{
			Resource: res, ScopeLogs: []*logspb.ScopeLogs{{LogRecords: []*logspb.LogRecord{{
				TimeUnixNano: 1, SeverityNumber: logspb.SeverityNumber_SEVERITY_NUMBER_INFO, Body: str("hello"),
			}}}},
		}}},
		model.Profiles: testutil.Profiles("svc", "cpu/nanoseconds", 1, testutil.Stack{Frames: []string{"main"}, Value: 1}),
	}
	for _, enc := range []string{config.EncodingProto, config.EncodingJSON} {
		for want, msg := range reqs {
			b, err := Encode(enc, msg, nil)
			if err != nil {
				t.Fatal(err)
			}
			sig, got, err := Detect(enc, b)
			if err != nil || sig != want || !proto.Equal(got, msg) {
				t.Errorf("%s %s: got %s, %v", enc, want, sig, err)
			}
		}
	}
	if _, _, err := Detect(config.EncodingProto, []byte{0xff}); err == nil {
		t.Error("garbage accepted")
	}
	if _, _, err := Detect(config.EncodingJSON, []byte(`{"other":1}`)); err == nil {
		t.Error("unknown JSON accepted")
	}
}

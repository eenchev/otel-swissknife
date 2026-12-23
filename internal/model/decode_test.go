package model

import (
	"bytes"
	"testing"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func strValue(s string) *commonpb.AnyValue {
	return &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: s}}
}

// fullRequests have each field that the fast decoder knows.
func fullRequests() map[Signal]proto.Message {
	attrs := []*commonpb.KeyValue{
		{Key: "s", Value: strValue("é")},
		{Key: "none"},
		{Value: &commonpb.AnyValue{}},
		{Key: "b", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: true}}},
		{Key: "i", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: -5}}},
		{Key: "d", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: 1.5}}},
		{Key: "y", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_BytesValue{BytesValue: []byte{0, 1}}}},
		{Key: "a", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_ArrayValue{ArrayValue: &commonpb.ArrayValue{
			Values: []*commonpb.AnyValue{strValue("x"), {}},
		}}}},
		{Key: "k", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_KvlistValue{KvlistValue: &commonpb.KeyValueList{
			Values: []*commonpb.KeyValue{{Key: "n", Value: strValue("")}},
		}}}},
	}
	res := &resourcepb.Resource{
		Attributes: attrs, DroppedAttributesCount: 1, EntityRefs: []*commonpb.EntityRef{{Type: "host", IdKeys: []string{"i"}}},
	}
	scope := &commonpb.InstrumentationScope{Name: "n", Version: "v", Attributes: attrs, DroppedAttributesCount: 2}
	id, id8, f := []byte("0123456789abcdef"), []byte("01234567"), 2.5
	exemplars := []*metricspb.Exemplar{{TraceId: id, SpanId: id8, Value: &metricspb.Exemplar_AsInt{AsInt: 1}}}
	number := []*metricspb.NumberDataPoint{
		{
			Attributes: attrs, StartTimeUnixNano: 1, TimeUnixNano: 2, Flags: 1, Exemplars: exemplars,
			Value: &metricspb.NumberDataPoint_AsDouble{AsDouble: 0},
		},
		{Value: &metricspb.NumberDataPoint_AsInt{AsInt: -1}},
		{},
	}
	metrics := []*metricspb.Metric{
		{
			Name: "g", Description: "d", Unit: "u", Metadata: attrs,
			Data: &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{DataPoints: number}},
		},
		{Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{DataPoints: number, AggregationTemporality: 2, IsMonotonic: true}}},
		{Data: &metricspb.Metric_Histogram{Histogram: &metricspb.Histogram{AggregationTemporality: 1, DataPoints: []*metricspb.HistogramDataPoint{{
			Attributes: attrs, StartTimeUnixNano: 1, TimeUnixNano: 2, Count: 3, Sum: &f, Min: &f, Max: &f, Flags: 1,
			BucketCounts: []uint64{1, 2}, ExplicitBounds: []float64{0.5}, Exemplars: exemplars,
		}, {}}}}},
		{Data: &metricspb.Metric_ExponentialHistogram{ExponentialHistogram: &metricspb.ExponentialHistogram{
			DataPoints: []*metricspb.ExponentialHistogramDataPoint{{Scale: -1}},
		}}},
		{Data: &metricspb.Metric_Summary{Summary: &metricspb.Summary{DataPoints: []*metricspb.SummaryDataPoint{{Sum: 1}}}}},
	}
	return map[Signal]proto.Message{
		Traces: &coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{
			{Resource: res, SchemaUrl: "u", ScopeSpans: []*tracepb.ScopeSpans{{Scope: scope, SchemaUrl: "w", Spans: []*tracepb.Span{
				{
					TraceId: id, SpanId: id8, ParentSpanId: id8, TraceState: "t", Flags: 1, Name: "n", Kind: 2,
					StartTimeUnixNano: 1, EndTimeUnixNano: 2, Attributes: attrs, DroppedAttributesCount: 1, DroppedEventsCount: 2,
					DroppedLinksCount: 3, Status: &tracepb.Status{Message: "m", Code: 2},
					Events: []*tracepb.Span_Event{{TimeUnixNano: 1, Name: "e", Attributes: attrs, DroppedAttributesCount: 1}, {}},
					Links:  []*tracepb.Span_Link{{TraceId: id, SpanId: id8, Attributes: attrs}},
				}, {},
			}}}},
			{},
		}},
		Logs: &collogspb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{
			{Resource: res, SchemaUrl: "u", ScopeLogs: []*logspb.ScopeLogs{{Scope: scope, SchemaUrl: "w", LogRecords: []*logspb.LogRecord{
				{
					TimeUnixNano: 1, ObservedTimeUnixNano: 2, SeverityNumber: 9, SeverityText: "INFO", Body: strValue("b"),
					Attributes: attrs, DroppedAttributesCount: 1, Flags: 1, TraceId: id, SpanId: id8, EventName: "e",
				}, {},
			}}}},
		}},
		Metrics: &colmetricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{
			{Resource: res, SchemaUrl: "u", ScopeMetrics: []*metricspb.ScopeMetrics{{Scope: scope, SchemaUrl: "w", Metrics: metrics}}},
		}},
	}
}

func TestFastUnmarshal(t *testing.T) {
	for sig, want := range fullRequests() {
		b, err := proto.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		got := NewRequest(sig)
		if !fastUnmarshal(b, got) || !proto.Equal(got, want) {
			t.Errorf("%s: got\n%v, want\n%v", sig, got, want)
		}
	}
	if fastUnmarshal(nil, NewRequest(Profiles)) {
		t.Error("the fast decoder takes profiles")
	}
}

// The library decodes what the fast decoder does not know, and finds the
// errors.
func TestUnmarshalOdd(t *testing.T) {
	msg := func(num protowire.Number, b []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, num, protowire.BytesType), b)
	}
	span := func(b []byte) []byte { return msg(1, msg(2, msg(2, b))) }
	deep := []byte{}
	for range maxNested + 5 {
		deep = msg(5, msg(1, deep))
	}
	for name, c := range map[string]struct {
		b  []byte
		ok bool
	}{
		"unknown field":   {span(msg(100, []byte("x"))), true},
		"status in parts": {span(append(msg(15, msg(2, []byte("m"))), msg(15, []byte{3 << 3, 2})...)), true},
		"nested":          {span(msg(9, msg(2, deep))), true},
		"bad utf-8":       {span(msg(5, []byte{0xff})), false},
		"bad key":         {span(msg(9, msg(1, []byte{0xff}))), false},
		"cut":             {span(msg(5, []byte("name")))[:8], false},
	} {
		got, want := &coltracepb.ExportTraceServiceRequest{}, &coltracepb.ExportTraceServiceRequest{}
		if fastUnmarshal(c.b, got) {
			t.Errorf("%s: the fast decoder takes it", name)
		}
		err := Unmarshal(c.b, got)
		if (err == nil) != c.ok || (proto.Unmarshal(c.b, want) == nil) != c.ok || (c.ok && !proto.Equal(got, want)) {
			t.Errorf("%s: got %v, %v; want %v", name, got, err, want)
		}
	}
}

// Borrow uses its memory again: nothing of a request may show in a later
// one, and a request can need more memory than all before it.
func TestBorrow(t *testing.T) {
	for round := range 6 {
		for sig, want := range fullRequests() {
			for range round * round * 10 {
				Merge(want, fullRequests()[sig])
			}
			raw, err := proto.Marshal(want)
			if err != nil {
				t.Fatal(err)
			}
			if round%2 == 1 { // the fast decoder gives up in the middle
				raw = protowire.AppendVarint(protowire.AppendTag(raw, 999, protowire.VarintType), 1)
				if err := proto.Unmarshal(raw, want); err != nil {
					t.Fatal(err)
				}
			}
			got, release, err := Borrow(sig, raw)
			if err != nil || !proto.Equal(got, want) {
				t.Errorf("%s, round %d: %v", sig, round, err)
			}
			release()
		}
	}
	if _, release, err := Borrow(Traces, []byte{0xff}); err == nil {
		t.Error("bad data is no error")
	} else {
		release()
	}
}

func TestSlab(t *testing.T) {
	s := slab[int]{reuse: true}
	for range 3 {
		seen := map[*int]bool{}
		for i := range 40 {
			r := s.run(i * 40)
			for j := range append(r, *s.one()) {
				if j < len(r) && (r[j] != 0 || seen[&r[j]]) {
					t.Fatal("a value is not zero, or has two owners")
				}
				if j < len(r) {
					r[j], seen[&r[j]] = 1, true
				}
			}
		}
		s.reset()
	}
	for range 2 * maxBlocks {
		s.run(blockLen)
	}
	s.reset()
	if len(s.blocks) != maxBlocks {
		t.Errorf("%d blocks kept", len(s.blocks))
	}
}

func FuzzFastUnmarshal(f *testing.F) {
	for sig, msg := range fullRequests() {
		b, _ := proto.Marshal(msg)
		f.Add(string(sig), b)
	}
	f.Fuzz(func(t *testing.T, s string, b []byte) {
		sig, err := ParseSignal(s)
		if err != nil {
			return
		}
		got, want := NewRequest(sig), NewRequest(sig)
		if !fastUnmarshal(b, got) {
			return
		}
		if err := proto.Unmarshal(b, want); err != nil {
			t.Fatalf("the library refuses it: %v", err)
		}
		g, err := proto.MarshalOptions{Deterministic: true}.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		// Not proto.Equal: a NaN is not equal to itself.
		if w, _ := (proto.MarshalOptions{Deterministic: true}).Marshal(want); !bytes.Equal(g, w) {
			t.Fatalf("got\n%v, want\n%v", got, want)
		}
		lent, release, err := Borrow(sig, b)
		defer release()
		if err != nil {
			t.Fatal(err)
		}
		if l, _ := (proto.MarshalOptions{Deterministic: true}).Marshal(lent); !bytes.Equal(g, l) {
			t.Fatalf("borrowed\n%v, want\n%v", lent, want)
		}
	})
}

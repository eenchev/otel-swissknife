package pipeline

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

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

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cardinality"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// oddRequests makes requests with problems for each inspection.
type oddRequests struct {
	*rand.Rand
	now uint64
}

func (o oddRequests) id(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(o.IntN(3))
	}
	return b
}

func (o oddRequests) attrs() (out []*commonpb.KeyValue) {
	values := []*commonpb.KeyValue{
		testutil.Str("http.request.method", "GET"), testutil.Str("http.method", "POST"), testutil.Str("Bad Name", "x"),
		testutil.Int("http.route", 5), testutil.Str("user.mail", "jane"+strconv.Itoa(o.IntN(9))+"@example.com"),
		testutil.Str("db.password", "hunter2"+strconv.Itoa(o.IntN(9))), testutil.Str("card", "4111 1111 1111 1111"),
		testutil.Str("pod", fmt.Sprint("pod-", o.IntN(40))), testutil.Str("text", strings.Repeat("é", 150)),
		{Key: "none"},
		testutil.Str("peer", "10.1.2."+strconv.Itoa(o.IntN(9))), testutil.Int("n", int64(o.IntN(30))),
		{Key: "f", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: 1.5}}},
		{Key: "b", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: true}}},
		{Key: "raw", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_BytesValue{BytesValue: o.id(5)}}},
		{Key: "list", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_ArrayValue{ArrayValue: &commonpb.ArrayValue{
			Values: []*commonpb.AnyValue{testutil.Str("", "a").Value, testutil.Int("", 3).Value},
		}}}},
		{Key: "map", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_KvlistValue{KvlistValue: &commonpb.KeyValueList{
			Values: []*commonpb.KeyValue{testutil.Str("in", "deep")},
		}}}},
	}
	for _, i := range o.Perm(len(values))[:o.IntN(8)] {
		out = append(out, values[i])
	}
	return out
}

func (o oddRequests) resource() *resourcepb.Resource {
	switch o.IntN(8) {
	case 0:
		return nil
	case 1:
		return &resourcepb.Resource{Attributes: o.attrs()}
	}
	return &resourcepb.Resource{Attributes: append(o.attrs(), testutil.Str("service.name", fmt.Sprint("svc-", o.IntN(8))),
		testutil.Str("service.namespace", "shop"), testutil.Str("telemetry.sdk.language", "go"))}
}

func (o oddRequests) name() string {
	return []string{"", "GET /a", "9 bad", "queue.depth", strings.Repeat("long ", 80), "x" + strconv.Itoa(o.IntN(30))}[o.IntN(6)]
}

func (o oddRequests) time() uint64 {
	return []uint64{0, o.now, o.now + 3600e9, o.now - 48*3600e9}[o.IntN(4)]
}

func (o oddRequests) metric() *metricspb.Metric {
	f := 2.5
	ex := []*metricspb.Exemplar{{TraceId: o.id(16), SpanId: o.id(8), Value: &metricspb.Exemplar_AsInt{AsInt: 1}, FilteredAttributes: o.attrs()}}
	m := &metricspb.Metric{Name: o.name(), Unit: "s", Description: "d"}
	n := o.IntN(4)
	number := make([]*metricspb.NumberDataPoint, 0, 2*n)
	for range n {
		number = append(number, &metricspb.NumberDataPoint{
			Attributes: o.attrs(), TimeUnixNano: o.time(), Value: &metricspb.NumberDataPoint_AsInt{AsInt: 4}, Exemplars: ex,
		}, &metricspb.NumberDataPoint{TimeUnixNano: o.time(), Value: &metricspb.NumberDataPoint_AsDouble{AsDouble: 0.5}})
	}
	switch o.IntN(5) {
	case 0:
		m.Data = &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{DataPoints: number}}
	case 1:
		m.Data = &metricspb.Metric_Sum{Sum: &metricspb.Sum{DataPoints: number, AggregationTemporality: 2, IsMonotonic: true}}
	case 2:
		m.Data = &metricspb.Metric_Histogram{Histogram: &metricspb.Histogram{DataPoints: []*metricspb.HistogramDataPoint{{
			Attributes: o.attrs(), TimeUnixNano: o.time(), Count: 3, Sum: &f, Max: &f, BucketCounts: []uint64{1, 2},
			ExplicitBounds: []float64{0.5}, Exemplars: ex,
		}}}}
	case 3:
		m.Data = &metricspb.Metric_ExponentialHistogram{ExponentialHistogram: &metricspb.ExponentialHistogram{
			DataPoints: []*metricspb.ExponentialHistogramDataPoint{{Attributes: o.attrs(), Scale: 2, Count: 1}},
		}}
	default:
		m.Data = &metricspb.Metric_Summary{Summary: &metricspb.Summary{DataPoints: []*metricspb.SummaryDataPoint{{Attributes: o.attrs(), Sum: 1}}}}
	}
	return m
}

func (o oddRequests) span() *tracepb.Span {
	return &tracepb.Span{
		TraceId: o.id(16), SpanId: o.id(o.IntN(2) * 8), Name: o.name(), Kind: tracepb.Span_SpanKind(o.IntN(6)),
		StartTimeUnixNano: o.now, EndTimeUnixNano: o.time(), Attributes: o.attrs(), TraceState: "a=b",
		Status: &tracepb.Status{Code: tracepb.Status_StatusCode(o.IntN(3)), Message: "m"},
		Events: []*tracepb.Span_Event{{Name: "e", Attributes: o.attrs()}}, Links: []*tracepb.Span_Link{{TraceId: o.id(16)}},
	}
}

func (o oddRequests) log() *logspb.LogRecord {
	return &logspb.LogRecord{
		TimeUnixNano: o.time(), SeverityNumber: logspb.SeverityNumber(o.IntN(24)), Body: testutil.Str("", o.name()+" from 10.0.0.1").Value,
		Attributes: o.attrs(), TraceId: o.id(16), SpanId: o.id(8), EventName: "ev",
	}
}

func (o oddRequests) request(sig model.Signal) proto.Message {
	scope := &commonpb.InstrumentationScope{Name: "lib", Version: "1", Attributes: o.attrs()}
	switch sig {
	case model.Traces:
		out := &coltracepb.ExportTraceServiceRequest{}
		for range o.IntN(4) {
			twice := o.span()
			out.ResourceSpans = append(out.ResourceSpans, &tracepb.ResourceSpans{
				Resource: o.resource(), ScopeSpans: []*tracepb.ScopeSpans{{Scope: scope, Spans: []*tracepb.Span{twice, o.span(), o.span(), twice}}},
			})
		}
		return out
	case model.Metrics:
		out := &colmetricspb.ExportMetricsServiceRequest{}
		for range o.IntN(4) {
			out.ResourceMetrics = append(out.ResourceMetrics, &metricspb.ResourceMetrics{
				Resource: o.resource(), ScopeMetrics: []*metricspb.ScopeMetrics{{Metrics: []*metricspb.Metric{o.metric(), o.metric()}}},
			})
		}
		return out
	case model.Profiles:
		return testutil.Profiles(fmt.Sprint("svc-", o.IntN(4)), "cpu", byte(o.IntN(9)))
	default:
		out := &collogspb.ExportLogsServiceRequest{}
		for range o.IntN(4) {
			twice := o.log()
			out.ResourceLogs = append(out.ResourceLogs, &logspb.ResourceLogs{
				Resource: o.resource(), ScopeLogs: []*logspb.ScopeLogs{{Scope: scope, LogRecords: []*logspb.LogRecord{o.log(), twice, twice}}},
			})
		}
		return out
	}
}

// inspected gives many requests to a new pipeline and returns all that it
// found, as JSON. The clock stands still.
func inspected(t *testing.T, handle func(p *Pipeline, sig model.Signal, raw []byte)) (out string) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		fm, err := forwarder.NewManager("async", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer fm.Close()
		cm := capture.NewManager(50, "")
		for _, sig := range model.AllSignals {
			for i, s := range []*capture.Sampling{nil, {MaxPerKey: 3, Key: "name"}} {
				id := fmt.Sprint(sig, i)
				d := capture.Definition{ID: id, Signal: sig, Limits: capture.Limits{MaxItems: 5000}, Sampling: s}
				if _, err := cm.Create(d); err != nil {
					t.Fatal(err)
				}
			}
		}
		p := New(stats.NewRegistry(), cm, fm, 5000, 1)
		limits := config.Limits{MaxAttributes: 5, MaxAttributeValueLength: 100, MaxMetricSeries: 10, MaxAttributeValues: 5}
		if err := p.SetLimits(limits); err != nil {
			t.Fatal(err)
		}
		o := oddRequests{rand.New(rand.NewPCG(1, 2)), uint64(time.Now().UnixNano())}
		for i := range 400 {
			sig := model.AllSignals[i%len(model.AllSignals)]
			raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(o.request(sig))
			if err != nil {
				t.Fatal(err)
			}
			if i%10 == 9 { // a field of a newer OTLP version
				raw = protowire.AppendVarint(protowire.AppendTag(raw, 999, protowire.VarintType), 1)
			}
			handle(p, sig, raw)
		}
		p.Close()
		out = found(t, p, cm)
	})
	return out
}

func found(t *testing.T, p *Pipeline, cm *capture.Manager) string {
	t.Helper()
	var b strings.Builder
	add := func(name string, v any) {
		j, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "%s: %s\n", name, j)
	}
	add("checks", p.Checks.State())
	add("pii", p.PII.State())
	add("clock", p.Clock.State())
	add("duplicates", p.Dups.Report(""))
	add("map", p.Map.Report("", time.Now()))
	card := p.Cardinality.Overview()
	add("cardinality", card)
	for _, m := range card.Metrics {
		d, _ := p.Cardinality.Detail(m.Name)
		slices.SortFunc(d.Keys, func(a, b cardinality.Attribute) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) })
		add("metric "+m.Name, d)
	}
	for _, sig := range model.AllSignals {
		add("stats", p.Stats.Get(sig).Detail(1000))
		add("attributes", p.Stats.Get(sig).Attributes())
		for _, c := range cm.List(sig) {
			s, err := cm.Session(c.ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range s.Records() {
				otlp, err := r.OTLP()
				if err != nil {
					t.Fatal(err)
				}
				enc, err := proto.MarshalOptions{Deterministic: true}.Marshal(otlp)
				if err != nil {
					t.Fatal(err)
				}
				add(c.ID, []any{
					r.Seq, r.Service, r.Name, r.Type, r.Error, r.TraceID, r.ExemplarTraceIDs, r.Resource(), r.Scope(), r.Item(), enc,
				})
			}
		}
	}
	return b.String()
}

// An analyzer inspects objects that point into the event and are used again.
// The results must be the ones of a request that stays in memory, also
// after the bytes of the event change.
func TestEventsLeaveNothing(t *testing.T) {
	want := inspected(t, func(p *Pipeline, sig model.Signal, raw []byte) {
		msg := model.NewRequest(sig)
		if err := model.Unmarshal(raw, msg); err != nil {
			t.Fatal(err)
		}
		p.Handle(sig, msg, raw, Meta{Transport: "grpc", Size: len(raw), NoForward: true})
	})
	got := inspected(t, func(p *Pipeline, sig model.Signal, raw []byte) {
		if err := p.HandleEvent(&ingest.Event{Signal: sig, Receiver: "grpc", Canonical: raw}, EventOptions{}); err != nil {
			t.Fatal(err)
		}
		for i := range raw {
			raw[i] = '#'
		}
	})
	if n := strings.Count(want, "\n"); n < 1000 || strings.Contains(want, "##") {
		t.Fatalf("%d lines", n)
	}
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := range min(len(w), len(g)) {
		if w[i] != g[i] {
			at := 0
			for at < min(len(w[i]), len(g[i])) && w[i][at] == g[i][at] {
				at++
			}
			from := max(at-200, 0)
			t.Fatalf("got\n%.400s\nwant\n%.400s", g[i][from:], w[i][from:])
		}
	}
	if len(w) != len(g) {
		t.Errorf("%d lines, want %d", len(g), len(w))
	}
}

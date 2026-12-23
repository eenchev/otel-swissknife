package parity

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// perfBody makes request r of the load: n items of at most 5 services. A
// profile has n samples.
func perfBody(sig model.Signal, r, n, pad int) proto.Message {
	groups := min(n, 5)
	each := n / groups
	now := uint64(time.Now().UnixNano())
	switch sig {
	case model.Metrics:
		out := &colmetricspb.ExportMetricsServiceRequest{}
		for g := range groups {
			out.ResourceMetrics = append(out.ResourceMetrics, &metricspb.ResourceMetrics{
				Resource: perfResource(r + g), ScopeMetrics: []*metricspb.ScopeMetrics{{Scope: perfScope, Metrics: perfMetrics(now, each)}},
			})
		}
		return out
	case model.Logs:
		out := &collogspb.ExportLogsServiceRequest{}
		for g := range groups {
			out.ResourceLogs = append(out.ResourceLogs, &logspb.ResourceLogs{
				Resource: perfResource(r + g), ScopeLogs: []*logspb.ScopeLogs{{Scope: perfScope, LogRecords: perfLogs(now, each)}},
			})
		}
		return out
	case model.Profiles:
		return perfProfile(r, now, n)
	default:
		out := &coltracepb.ExportTraceServiceRequest{}
		for g := range groups {
			out.ResourceSpans = append(out.ResourceSpans, &tracepb.ResourceSpans{
				Resource: perfResource(r + g), ScopeSpans: []*tracepb.ScopeSpans{{Scope: perfScope, Spans: perfSpans(now, each, pad)}},
			})
		}
		return out
	}
}

var perfScope = &commonpb.InstrumentationScope{Name: "io.opentelemetry.http", Version: "2.1.0"}

func perfResource(i int) *resourcepb.Resource {
	return &resourcepb.Resource{Attributes: []*commonpb.KeyValue{
		testutil.Str("service.name", fmt.Sprintf("svc-%d", i%20)), testutil.Str("service.version", "1.4.2"),
		testutil.Str("deployment.environment.name", "production"), testutil.Str("k8s.namespace.name", "shop"),
		testutil.Str("k8s.pod.name", fmt.Sprintf("svc-%d-7c9d8b6f5-%d", i%20, i%5)),
		testutil.Str("host.name", fmt.Sprintf("ip-10-0-0-%d", i%50)),
	}}
}

// randomID is an id without a zero byte.
func randomID(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(rand.IntN(255) + 1)
	}
	return b
}

func perfSpans(now uint64, n, pad int) (out []*tracepb.Span) {
	padding := strings.Repeat("x", pad)
	for i := range n {
		st := &tracepb.Status{}
		if i%50 == 0 {
			st = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR, Message: "upstream timeout"}
		}
		out = append(out, &tracepb.Span{
			TraceId: randomID(16), SpanId: randomID(8), ParentSpanId: randomID(8), Name: fmt.Sprintf("GET /item/%d", i%20),
			Kind: tracepb.Span_SPAN_KIND_SERVER, StartTimeUnixNano: now - 5e7, EndTimeUnixNano: now, Status: st,
			Attributes: []*commonpb.KeyValue{
				testutil.Str("http.request.method", "GET"), testutil.Str("url.path", fmt.Sprintf("/item/%d", rand.IntN(100_000))),
				testutil.Str("http.route", "/item/{id}"), testutil.Int("http.response.status_code", 200),
				testutil.Str("server.address", "shop.example.com"), testutil.Str("network.protocol.version", "1.1"),
			},
		})
		if pad > 0 {
			s := out[len(out)-1]
			s.Attributes = append(s.Attributes, testutil.Str("pad", padding))
		}
	}
	return out
}

func perfLogs(now uint64, n int) (out []*logspb.LogRecord) {
	for i := range n {
		sev, text := logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "INFO"
		if i%50 == 0 {
			sev, text = logspb.SeverityNumber_SEVERITY_NUMBER_ERROR, "ERROR"
		}
		out = append(out, &logspb.LogRecord{
			TimeUnixNano: now + rand.Uint64N(1e9), ObservedTimeUnixNano: now, SeverityNumber: sev, SeverityText: text,
			TraceId: randomID(16), SpanId: randomID(8),
			Body: testutil.Str("", fmt.Sprintf("request handled: order %d for customer %d in %d ms",
				rand.IntN(1e6), rand.IntN(1e5), rand.IntN(900))).GetValue(),
			Attributes: []*commonpb.KeyValue{
				testutil.Str("http.route", "/item/{id}"), testutil.Str("code.function.name", "shop.Handle"),
				testutil.Int("thread.id", int64(i%32)),
			},
		})
	}
	return out
}

// perfMetrics are n data points, 10 (or the rest) of each metric. One of 5
// metrics is a histogram.
func perfMetrics(now uint64, n int) (out []*metricspb.Metric) {
	for m := 0; n > 0; m, n = m+1, n-10 {
		hist := make([]*metricspb.HistogramDataPoint, 0, 10)
		sums := make([]*metricspb.NumberDataPoint, 0, 10)
		for i := range min(n, 10) {
			attrs := []*commonpb.KeyValue{
				testutil.Str("http.route", fmt.Sprintf("/route/%d", i)), testutil.Str("http.request.method", "GET"),
				testutil.Int("http.response.status_code", 200),
			}
			sum := rand.Float64() * 100
			hist = append(hist, &metricspb.HistogramDataPoint{
				Attributes: attrs, StartTimeUnixNano: now - 1e10, TimeUnixNano: now, Count: 100, Sum: &sum,
				ExplicitBounds: []float64{.005, .01, .025, .05, .075, .1, .25, .5, .75, 1, 2.5, 5, 7.5, 10},
				BucketCounts:   []uint64{1, 5, 10, 20, 20, 10, 9, 8, 7, 5, 2, 1, 1, 1, 0},
			})
			sums = append(sums, &metricspb.NumberDataPoint{
				Attributes: attrs, StartTimeUnixNano: now - 1e10, TimeUnixNano: now,
				Value: &metricspb.NumberDataPoint_AsInt{AsInt: rand.Int64N(1e6)},
			})
		}
		if m%5 == 0 {
			out = append(out, &metricspb.Metric{
				Name: fmt.Sprintf("http.server.request.duration.%d", m), Unit: "s",
				Data: &metricspb.Metric_Histogram{Histogram: &metricspb.Histogram{AggregationTemporality: 2, DataPoints: hist}},
			})
			continue
		}
		out = append(out, &metricspb.Metric{
			Name: fmt.Sprintf("app.requests.%d", m), Unit: "{request}",
			Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{IsMonotonic: true, AggregationTemporality: 2, DataPoints: sums}},
		})
	}
	return out
}

// perfProfile has n samples with stacks of 20 frames of 200 functions.
func perfProfile(r int, now uint64, n int) proto.Message {
	stacks := make([]testutil.Stack, n)
	for s := range stacks {
		frames := make([]string, 20)
		for i := range frames {
			frames[i] = fmt.Sprintf("github.com/shop/pkg%d.(*T).Func%d", i, rand.IntN(10))
		}
		stacks[s] = testutil.Stack{Frames: frames, Value: 10_000_000}
	}
	out := testutil.Profiles(fmt.Sprintf("svc-%d", r%20), "cpu/nanoseconds", 1, stacks...)
	p := out.GetResourceProfiles()[0].GetScopeProfiles()[0].GetProfiles()[0]
	p.ProfileId, p.TimeUnixNano = randomID(16), now
	return out
}

package checks

import (
	"strings"
	"testing"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func runSized(c *Checker, msg proto.Message, size int) {
	s := c.Begin(size)
	model.Walk(msg, s.Item)
	s.Done()
}

func TestLimitsOffByDefault(t *testing.T) {
	c := New()
	long := testutil.Str("app.note", strings.Repeat("x", 10_000))
	runSized(c, testutil.Traces("shop", testutil.Span(1, 1, 0, "a", tracepb.Span_SPAN_KIND_SERVER, 1, false, long)), 1<<30)
	if r := c.Report(""); len(r.Issues) != 0 {
		t.Errorf("no limits set, got %+v", r.Issues)
	}
	if c.Limits() != (config.Limits{}) {
		t.Errorf("limits %+v", c.Limits())
	}
}

func TestSpanLimits(t *testing.T) {
	c := New()
	c.SetLimits(config.Limits{
		MaxRequestSize: 1000, MaxAttributeNameLength: 10, MaxAttributeValueLength: 5, MaxAttributes: 2,
	})
	sp := testutil.Span(1, 1, 0, "a", tracepb.Span_SPAN_KIND_SERVER, 1, false,
		testutil.Str("app.v", "123456"),            // value too long
		testutil.Str("app.very_long_key", "x"),     // name too long
		testutil.Str("app.ok", "y"),                // third attribute
		testutil.Int("app.n", 1234567890123456789), // int: never too long
	)
	runSized(c, testutil.Traces("shop", sp), 2000)
	runSized(c, testutil.Traces("shop", sp), 500)
	r := c.Report("")
	cases := []struct {
		rule, subject string
		count         uint64
		max           int
	}{
		{RequestTooLarge, "payload", 1, 2000},
		{ValueTooLong, "app.v", 2, 6},
		{NameTooLong, "app.very_long_key", 2, 17},
		{TooManyAttrs, "attributes", 2, 4},
	}
	for _, tc := range cases {
		is := find(r, tc.rule, tc.subject)
		if is == nil || is.Count != tc.count || is.Max != tc.max || is.Level != "limit" {
			t.Errorf("%s %s: got %+v, want count %d max %d", tc.rule, tc.subject, is, tc.count, tc.max)
		}
	}
	if is := find(r, ValueTooLong, "app.n"); is != nil {
		t.Errorf("int value flagged: %+v", is)
	}
	hits := c.LimitCounts(model.Traces)
	if hits[RequestTooLarge] != 1 || hits[TooManyAttrs] != 2 || hits[BodyTooLarge] != 0 {
		t.Errorf("hits %v", hits)
	}
	c.Reset("")
	if c.LimitCounts(model.Traces)[ValueTooLong] != 2 {
		t.Error("reset must keep the limit counters")
	}
}

func TestMetricAndLogLimits(t *testing.T) {
	c := New()
	c.SetLimits(config.Limits{MaxMetricLabels: 0, MaxAttributes: 1, MaxLogBodySize: 4})
	// Data points use max_metric_labels, which is off: one attribute is fine.
	runSized(c, testutil.Gauge("shop", "queue.depth", 2), 10)
	logs := testutil.Logs("shop", logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "hello", "hi")
	logs.ResourceLogs[0].Resource.Attributes = append(logs.ResourceLogs[0].Resource.Attributes,
		testutil.Str("host.name", "h"))
	logs.ResourceLogs[0].ScopeLogs[0].LogRecords[1].Body = &commonpb.AnyValue{Value: &commonpb.AnyValue_KvlistValue{
		KvlistValue: &commonpb.KeyValueList{Values: []*commonpb.KeyValue{testutil.Str("k", "v")}},
	}}
	runSized(c, logs, 10)
	r := c.Report("")
	if is := find(r, BodyTooLarge, "body"); is == nil || is.Count != 2 || is.Max != 12 || is.Where != "log" {
		t.Errorf("body: %+v", is)
	}
	if is := find(r, TooManyAttrs, "attributes"); is == nil || is.Where != "resource" || is.Max != 2 || is.Count != 1 {
		t.Errorf("resource attributes: %+v", is)
	}

	c.SetLimits(config.Limits{MaxMetricLabels: 0 + 1})
	m := testutil.Gauge("shop", "queue.depth", 1)
	dp := m.ResourceMetrics[0].ScopeMetrics[0].Metrics[0].GetGauge().DataPoints[0]
	dp.Attributes = append(dp.Attributes, testutil.Str("queue", "a"))
	runSized(c, m, 10)
	if is := find(c.Report(""), TooManyLabels, "attributes"); is == nil || is.Where != "data point" || is.Max != 2 {
		t.Errorf("labels: %+v", is)
	}
}

func TestValueLen(t *testing.T) {
	if valueLen(nil) != 0 {
		t.Error("nil value")
	}
	b := &commonpb.AnyValue{Value: &commonpb.AnyValue_BytesValue{BytesValue: []byte{1, 2, 3}}}
	if valueLen(b) != 3 {
		t.Error("bytes value")
	}
}

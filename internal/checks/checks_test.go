package checks

import (
	"testing"

	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func run(c *Checker, msg proto.Message) {
	s := c.Begin(0)
	model.Walk(msg, s.Item)
	s.Done()
}

func find(r Report, rule, subject string) *Issue {
	for i := range r.Issues {
		if r.Issues[i].Rule == rule && r.Issues[i].Subject == subject {
			return &r.Issues[i]
		}
	}
	return nil
}

func TestSpanChecks(t *testing.T) {
	bad := testutil.Span(1, 1, 0, "GET /x", tracepb.Span_SPAN_KIND_SERVER, 1, false,
		testutil.Str("http.response.status_code", "200"), // wrong type
		testutil.Str("http.method", "GET"),               // deprecated
		testutil.Str("userId", "42"),                     // not snake_case
		testutil.Str("app.tenant_id", "a"),               // fine
		testutil.Int("http.response.status_code", 200),   // fine
	)
	noID := testutil.Span(0, 2, 0, "child", tracepb.Span_SPAN_KIND_INTERNAL, 1, false)
	c := New()
	run(c, testutil.Traces("shop", bad, noID))
	run(c, testutil.Traces("", bad))
	r := c.Report("")
	if r.Checked != 3 {
		t.Errorf("checked %d, want 3", r.Checked)
	}
	cases := []struct {
		rule, subject, level string
		count                uint64
	}{
		{WrongType, "http.response.status_code", "error", 2},
		{Deprecated, "http.method", "warning", 2},
		{BadName, "userId", "warning", 2},
		{InvalidID, "trace_id", "error", 1},
		{MissingServiceName, "service.name", "error", 1},
	}
	for _, tc := range cases {
		is := find(r, tc.rule, tc.subject)
		if is == nil || is.Count != tc.count || is.Level != tc.level {
			t.Errorf("%s %s: got %+v, want count %d level %s", tc.rule, tc.subject, is, tc.count, tc.level)
		}
	}
	if is := find(r, WrongType, "http.response.status_code"); is.Detail != "should be int, got string" ||
		is.Services[0] != "shop" || is.Example != "GET /x" {
		t.Errorf("issue %+v", is)
	}
	if len(r.Issues) != len(cases) {
		t.Errorf("got %d issues, want %d: %+v", len(r.Issues), len(cases), r.Issues)
	}
	c.Reset("")
	if r := c.Report(""); len(r.Issues) != 0 || r.Checked != 0 {
		t.Errorf("after reset %+v", r)
	}
	// The counters of the self-metrics stay after a reset.
	hits := c.CheckCounts(model.Traces)
	if hits[WrongType] != 2 || hits[MissingServiceName] != 1 || hits[BadMetricName] != 0 || len(hits) != len(CheckRules) {
		t.Errorf("check counts %v", hits)
	}
}

func TestMetricAndLogChecks(t *testing.T) {
	c := New()
	run(c, testutil.Gauge("svc", "9lives", 2))
	run(c, testutil.Gauge("svc", "http.server.request.duration", 1))
	if is := find(c.Report(""), BadMetricName, "9lives"); is == nil || is.Count != 2 {
		t.Errorf("bad metric name %+v", is)
	}
	// Logs without trace context are fine; a half-set one is not.
	lc := New()
	req := testutil.Logs("svc", logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "a", "b")
	req.GetResourceLogs()[0].GetScopeLogs()[0].GetLogRecords()[1].SpanId = []byte{1, 2, 3, 4, 5, 6, 7, 8}
	run(lc, req)
	r := lc.Report("")
	if len(r.Issues) != 1 || r.Issues[0].Subject != "trace_id" || r.Issues[0].Where != "log" {
		t.Errorf("log issues %+v", r.Issues)
	}
}

func TestNames(t *testing.T) {
	for k, want := range map[string]bool{
		"service.name": true, "k8s.pod.name": true, "a_b.c1": true,
		"": false, "Service": false, "a..b": false, "a.": false, "1a": false, "a-b": false, "a b": false,
	} {
		if goodAttrName(k) != want {
			t.Errorf("goodAttrName(%q) = %v", k, !want)
		}
	}
	for n, want := range map[string]bool{"http.server.duration": true, "Http/Req-1": true, "_x": false, "a b": false} {
		if goodMetricName(n) != want {
			t.Errorf("goodMetricName(%q) = %v", n, !want)
		}
	}
}

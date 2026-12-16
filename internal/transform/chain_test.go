package transform

import (
	"strings"
	"testing"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func attr(kvs []*commonpb.KeyValue, k string) string {
	for _, kv := range kvs {
		if kv.GetKey() == k {
			return model.AnyToString(kv.GetValue())
		}
	}
	return ""
}

func TestTracesChain(t *testing.T) {
	ch, err := Compile([]config.Processor{
		{Name: "drop-health", Type: Filter, Signal: "traces", Conditions: []string{`span.name == "/health"`}},
		{Name: "tag", Type: Transform, Signal: "traces", Statements: []string{
			`set(span.attributes["env"], "dev")`, `set(resource.attributes["team"], "shop") where span.name == "GET"`,
		}},
		{Name: "off", Type: Filter, Signal: "traces", Disabled: true, Conditions: []string{`true`}},
	})
	if err != nil {
		t.Fatal(err)
	}
	in := testutil.Traces("web",
		testutil.Span(1, 1, 0, "/health", tracepb.Span_SPAN_KIND_SERVER, 1, false),
		testutil.Span(1, 2, 0, "GET", tracepb.Span_SPAN_KIND_SERVER, 1, false))
	out, raw, err := ch.Apply(model.Traces, in, nil)
	if err != nil || len(raw) == 0 {
		t.Fatal(err)
	}
	rs := out.(*coltracepb.ExportTraceServiceRequest).GetResourceSpans()[0]
	spans := rs.GetScopeSpans()[0].GetSpans()
	if len(spans) != 1 || spans[0].GetName() != "GET" || attr(spans[0].GetAttributes(), "env") != "dev" ||
		attr(rs.GetResource().GetAttributes(), "team") != "shop" {
		t.Errorf("result %v", out)
	}
	if len(in.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans()) != 2 {
		t.Error("the input was changed")
	}
	st := ch.Status()
	if len(st) != 3 || st[0].Items != 2 || st[0].Dropped != 1 || st[1].Items != 1 || st[0].Context != "span" {
		t.Errorf("status %+v", st)
	}
	// Everything filtered: nothing to forward.
	if out, _, err := ch.Apply(model.Traces, testutil.Traces("web",
		testutil.Span(1, 1, 0, "/health", tracepb.Span_SPAN_KIND_SERVER, 1, false)), nil); err != nil || out != nil {
		t.Errorf("all dropped: %v %v", out, err)
	}
	if ch.Active(model.Logs) || !ch.Active(model.Traces) {
		t.Error("active")
	}
}

func TestMetricsAndLogsChain(t *testing.T) {
	ch, err := Compile([]config.Processor{
		{Type: Filter, Signal: "metrics", Conditions: []string{`datapoint.attributes["idx"] == 1`}},
		{Type: Transform, Signal: "metrics", Context: "metric", Statements: []string{`set(metric.name, "renamed")`}},
		{Type: Filter, Signal: "logs", Conditions: []string{`IsMatch(log.body, "^debug")`}},
		{Type: Transform, Signal: "logs", Statements: []string{`set(log.attributes["n"], Len(log.body))`}},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := ch.Apply(model.Metrics, testutil.Gauge("db", "q", 3), nil)
	if err != nil {
		t.Fatal(err)
	}
	m := out.(*colmetricspb.ExportMetricsServiceRequest).GetResourceMetrics()[0].GetScopeMetrics()[0].GetMetrics()[0]
	if m.GetName() != "renamed" || len(m.GetGauge().GetDataPoints()) != 2 {
		t.Errorf("metric %v", m)
	}
	out, _, err = ch.Apply(model.Logs, testutil.Logs("api", logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "debug x", "hello"), nil)
	if err != nil {
		t.Fatal(err)
	}
	recs := out.(*collogspb.ExportLogsServiceRequest).GetResourceLogs()[0].GetScopeLogs()[0].GetLogRecords()
	if len(recs) != 1 || attr(recs[0].GetAttributes(), "n") != "5" {
		t.Errorf("logs %v", recs)
	}
	if ch.Config()[0].Name != "filter-1" || ch.Config()[0].Context != "datapoint" {
		t.Errorf("defaults %+v", ch.Config()[0])
	}
}

func TestCompileErrors(t *testing.T) {
	for _, tc := range []struct {
		p    config.Processor
		want string
	}{
		{config.Processor{Type: "x", Signal: "traces"}, "type must be"},
		{config.Processor{Type: Filter, Signal: "spans", Conditions: []string{"true"}}, "unknown signal"},
		{config.Processor{Type: Filter, Signal: "logs", Context: "span", Conditions: []string{"true"}}, "context"},
		{config.Processor{Type: Transform, Signal: "logs"}, "needs statements"},
		{config.Processor{Type: Transform, Signal: "logs", Statements: []string{"set(log.body"}}, "parse"},
		{config.Processor{Type: Transform, Signal: "logs", Statements: []string{`nosuch(log.body)`}}, "nosuch"},
	} {
		_, err := Compile([]config.Processor{tc.p})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: %v, want %q", tc.p, err, tc.want)
		}
	}
	if _, err := Compile([]config.Processor{
		{Name: "a", Type: Filter, Signal: "logs", Conditions: []string{"true"}},
		{Name: "a", Type: Filter, Signal: "logs", Conditions: []string{"true"}},
	}); err == nil {
		t.Error("duplicate name accepted")
	}
}

// A runtime error is counted and the item kept.
func TestStatementErrors(t *testing.T) {
	ch, err := Compile([]config.Processor{
		{Type: Transform, Signal: "logs", Statements: []string{
			`merge_maps(log.attributes, log.body, "upsert")`, `set(log.attributes["ok"], true)`,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, _, _ := ch.Apply(model.Logs, testutil.Logs("api", logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "a"), nil)
	if out == nil {
		t.Fatal("item lost")
	}
	if st := ch.Status()[0]; st.Errors != 1 || st.LastError == "" || attr(out.(*collogspb.ExportLogsServiceRequest).
		GetResourceLogs()[0].GetScopeLogs()[0].GetLogRecords()[0].GetAttributes(), "ok") != "true" {
		t.Errorf("status %+v", st)
	}
}

// The example config compiles.
func TestExample(t *testing.T) {
	cfg, err := config.Load("../../examples/transforms/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Compile(cfg.Processors); err != nil {
		t.Fatal(err)
	}
}

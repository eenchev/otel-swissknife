package capture

import (
	"testing"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func spanViews() []*model.View {
	req := testutil.Traces("checkout",
		testutil.Span(1, 1, 0, "GET /api/pay", tracepb.Span_SPAN_KIND_SERVER, 2500, true, testutil.Str("http.route", "/api/pay"), testutil.Int("http.status_code", 500)),
		testutil.Span(1, 2, 1, "SELECT", tracepb.Span_SPAN_KIND_CLIENT, 10, false),
	)
	var vs []*model.View
	model.WalkTraces(req, func(v *model.View) { vs = append(vs, v) })
	return vs
}

func TestFilterTraces(t *testing.T) {
	vs := spanViews()
	cases := []struct {
		name  string
		match []Rule
		any   []Rule
		want  []bool
	}{
		{"empty matches all", nil, nil, []bool{true, true}},
		{"resource eq", []Rule{{Field: "resource.service.name", Op: "eq", Value: "checkout"}}, nil, []bool{true, true}},
		{"resource neq", []Rule{{Field: "resource.service.name", Op: "neq", Value: "checkout"}}, nil, []bool{false, false}},
		{"status code case-insensitive", []Rule{{Field: "status.code", Value: "error"}}, nil, []bool{true, false}},
		{"kind", []Rule{{Field: "kind", Op: "in", Value: "client, producer"}}, nil, []bool{false, true}},
		{"regex attr", []Rule{{Field: "attributes.http.route", Op: "regex", Value: "^/api/p"}}, nil, []bool{true, false}},
		{"not regex attr", []Rule{{Field: "attributes.http.route", Op: "not_regex", Value: "^/api/p"}}, nil, []bool{false, true}},
		{"not regex missing field", []Rule{{Field: "attributes.nope", Op: "not_regex", Value: "x"}}, nil, []bool{true, true}},
		{"int attr gt", []Rule{{Field: "attributes.http.status_code", Op: "gte", Value: "500"}}, nil, []bool{true, false}},
		{"duration gt", []Rule{{Field: "duration", Op: "gt", Value: "2s"}}, nil, []bool{true, false}},
		{"exists", []Rule{{Field: "parent_span_id", Op: "exists"}}, nil, []bool{false, true}},
		{"not_exists", []Rule{{Field: "attributes.http.route", Op: "not_exists"}}, nil, []bool{false, true}},
		{"prefix", []Rule{{Field: "name", Op: "prefix", Value: "GET"}}, nil, []bool{true, false}},
		{"contains", []Rule{{Field: "name", Op: "contains", Value: "LEC"}}, nil, []bool{false, true}},
		{"error field", []Rule{{Field: "error", Value: "true"}}, nil, []bool{true, false}},
		{"trace_id", []Rule{{Field: "trace_id", Value: "01010101010101010101010101010101"}}, nil, []bool{true, true}},
		{"any group", nil, []Rule{{Field: "name", Value: "SELECT"}, {Field: "duration", Op: "gt", Value: "1000"}}, []bool{true, true}},
		{"and + any", []Rule{{Field: "kind", Value: "server"}}, []Rule{{Field: "name", Value: "SELECT"}}, []bool{false, false}},
	}
	for _, c := range cases {
		f, err := Compile(model.Traces, c.match, c.any)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		for i, v := range vs {
			if got := f.Match(v); got != c.want[i] {
				t.Errorf("%s: span %d: got %v, want %v", c.name, i, got, c.want[i])
			}
		}
	}
}

func TestFilterMetricsAndLogs(t *testing.T) {
	var dps []*model.View
	model.WalkMetrics(testutil.Gauge("svc", "cpu", 3), func(v *model.View) { dps = append(dps, v) })
	f, err := Compile(model.Metrics, []Rule{{Field: "metric.type", Value: "gauge"}, {Field: "value", Op: "lt", Value: "2"}, {Field: "attributes.idx", Op: "neq", Value: "0"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]bool, 0, len(dps))
	for _, v := range dps {
		got = append(got, f.Match(v))
	}
	if got[0] || !got[1] || got[2] {
		t.Errorf("metrics filter: got %v, want [false true false]", got)
	}

	var logs []*model.View
	model.WalkLogs(testutil.Logs("svc", logspb.SeverityNumber_SEVERITY_NUMBER_ERROR, "card declined", "ok"), func(v *model.View) { logs = append(logs, v) })
	f, err = Compile(model.Logs, []Rule{{Field: "severity", Value: "ERROR"}, {Field: "body", Op: "contains", Value: "declined"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Match(logs[0]) || f.Match(logs[1]) {
		t.Error("logs filter mismatch")
	}
}

func TestFilterErrors(t *testing.T) {
	for _, r := range []Rule{
		{Field: "nope", Value: "x"},
		{Field: "name", Op: "regex", Value: "("},
		{Field: "name", Op: "not_regex", Value: "("},
		{Field: "duration", Op: "gt", Value: "soon"},
		{Field: "name", Op: "like", Value: "x"},
	} {
		if _, err := Compile(model.Traces, []Rule{r}, nil); err == nil {
			t.Errorf("rule %+v: expected an error", r)
		}
	}
	if _, err := Compile(model.Logs, []Rule{{Field: "duration", Op: "gt", Value: "1"}}, nil); err == nil {
		t.Error("duration is not a logs field")
	}
}

func TestFilterJSON(t *testing.T) {
	bodies := []string{`{"msg":"ok","level":"info"}`, ` [1, 2] `, "plain text", `{"broken":`, "42", ""}
	var logs []*model.View
	model.WalkLogs(testutil.Logs("svc", logspb.SeverityNumber_SEVERITY_NUMBER_INFO, bodies...),
		func(v *model.View) { logs = append(logs, v) })
	f, err := Compile(model.Logs, []Rule{{Field: "body", Op: "json"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []bool{true, true, false, false, false, false}
	for i, v := range logs {
		if got := f.Match(v); got != want[i] {
			t.Errorf("body %q: got %v, want %v", bodies[i], got, want[i])
		}
	}
	// A map body is structured, so it is JSON.
	logs[2].Log().Body = &commonpb.AnyValue{Value: &commonpb.AnyValue_KvlistValue{KvlistValue: &commonpb.KeyValueList{
		Values: []*commonpb.KeyValue{{Key: "k", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "v"}}}},
	}}}
	if !f.Match(logs[2]) {
		t.Error("map body: want a match")
	}
	for _, x := range []any{map[string]any{"a": 1}, []any{1}} {
		if !isJSON(x) {
			t.Errorf("isJSON(%v) = false", x)
		}
	}
	if isJSON(int64(1)) {
		t.Error("isJSON(1) = true")
	}
}

package sampling

import (
	"strings"
	"testing"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

const server = tracepb.Span_SPAN_KIND_SERVER

func boolKV(k string, v bool) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: v}}}
}

func dblKV(k string, v float64) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: v}}}
}

// slowError: 2 spans, 1500 ms, one ERROR, with attributes.
func slowError() *Trace {
	root := testutil.Span(1, 1, 0, "GET /pay", server, 1500, false,
		testutil.Str("http.route", "/pay"), testutil.Int("http.response.status_code", 500), boolKV("debug", true))
	root.TraceState = "vendor=a, team=checkout"
	root.Flags = 1
	child := testutil.Span(1, 2, 1, "SELECT", tracepb.Span_SPAN_KIND_CLIENT, 20, true, dblKV("db.rows", 2.5))
	child.Events = []*tracepb.Span_Event{{Name: "exception"}}
	return NewTrace(testutil.Traces("checkout", root, child))
}

// fastOK: 1 span, 10 ms, no error.
func fastOK() *Trace {
	return NewTrace(testutil.Traces("cart", testutil.Span(2, 3, 0, "GET /health", server, 10, false,
		testutil.Str("http.route", "/health"))))
}

func policy(t *testing.T, y string) *Policy {
	t.Helper()
	ps, err := Parse(y)
	if err != nil {
		t.Fatal(err)
	}
	return ps[0]
}

func TestPolicies(t *testing.T) {
	cases := []struct {
		name, yaml string
		slow, fast Decision
	}{
		{"always", "- {name: a, type: always_sample}", Sampled, Sampled},
		{"latency", "- {name: a, type: latency, latency: {threshold_ms: 1000}}", Sampled, NotSampled},
		{"latency upper", "- {name: a, type: latency, latency: {threshold_ms: 5, upper_threshold_ms: 100}}", NotSampled, Sampled},
		{"status", "- {name: a, type: status_code, status_code: {status_codes: [ERROR]}}", Sampled, NotSampled},
		{"status unset", "- {name: a, type: status_code, status_code: {status_codes: [unset]}}", Sampled, Sampled},
		{"string", "- {name: a, type: string_attribute, string_attribute: {key: http.route, values: [/pay]}}", Sampled, NotSampled},
		{"string resource", "- {name: a, type: string_attribute, string_attribute: {key: service.name, values: [cart]}}", NotSampled, Sampled},
		{"string regex", "- {name: a, type: string_attribute, string_attribute: {key: http.route, values: ['^/h'], enabled_regex_matching: true}}", NotSampled, Sampled},
		{"string invert", "- {name: a, type: string_attribute, string_attribute: {key: http.route, values: [/health], invert_match: true}}", InvertSampled, InvertNotSampled},
		{"numeric", "- {name: a, type: numeric_attribute, numeric_attribute: {key: http.response.status_code, min_value: 500, max_value: 599}}", Sampled, NotSampled},
		{"numeric double", "- {name: a, type: numeric_attribute, numeric_attribute: {key: db.rows, max_value: 3}}", Sampled, NotSampled},
		{"bool", "- {name: a, type: boolean_attribute, boolean_attribute: {key: debug, value: true}}", Sampled, NotSampled},
		{"bool invert", "- {name: a, type: boolean_attribute, boolean_attribute: {key: debug, value: true, invert_match: true}}", InvertNotSampled, InvertSampled},
		{"span count", "- {name: a, type: span_count, span_count: {min_spans: 2}}", Sampled, NotSampled},
		{"span count max", "- {name: a, type: span_count, span_count: {min_spans: 1, max_spans: 1}}", NotSampled, Sampled},
		{"trace state", "- {name: a, type: trace_state, trace_state: {key: team, values: [checkout]}}", Sampled, NotSampled},
		{"trace flags", "- {name: a, type: trace_flags}", Sampled, NotSampled},
		{"prob 100", "- {name: a, type: probabilistic, probabilistic: {sampling_percentage: 100}}", Sampled, Sampled},
		{"prob 0", "- {name: a, type: probabilistic, probabilistic: {sampling_percentage: 0, hash_salt: x}}", NotSampled, NotSampled},
		{"ottl span", "- {name: a, type: ottl_condition, ottl_condition: {span: ['span.attributes[\"http.route\"] == \"/health\"']}}", NotSampled, Sampled},
		{"ottl event", "- {name: a, type: ottl_condition, ottl_condition: {spanevent: ['spanevent.name == \"exception\"']}}", Sampled, NotSampled},
		{"and", `- {name: a, type: and, and: {and_sub_policy: [
    {name: b, type: status_code, status_code: {status_codes: [ERROR]}},
    {name: c, type: latency, latency: {threshold_ms: 1000}}]}}`, Sampled, NotSampled},
		{"not", "- {name: a, type: not, not: {not_sub_policy: {name: b, type: latency, latency: {threshold_ms: 1000}}}}", NotSampled, Sampled},
		{"drop", "- {name: a, type: drop, drop: {drop_sub_policy: [{name: b, type: string_attribute, string_attribute: {key: http.route, values: [/health]}}]}}", NotSampled, Dropped},
		{"rate", "- {name: a, type: rate_limiting, rate_limiting: {spans_per_second: 10}}", Skipped, Skipped},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := policy(t, tc.yaml)
			if d := p.Evaluate(slowError()); d != tc.slow {
				t.Errorf("slow error trace: %s, want %s", d, tc.slow)
			}
			if d := p.Evaluate(fastOK()); d != tc.fast {
				t.Errorf("fast trace: %s, want %s", d, tc.fast)
			}
		})
	}
}

func TestProbabilisticRatio(t *testing.T) {
	p := policy(t, "- {name: a, type: probabilistic, probabilistic: {sampling_percentage: 25}}")
	kept := 0
	for i := range 4000 {
		id := []byte{byte(i), byte(i >> 8), 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7}
		if p.Evaluate(&Trace{ID: id}) == Sampled {
			kept++
		}
	}
	if kept < 850 || kept > 1150 {
		t.Errorf("kept %d of 4000, want about 1000", kept)
	}
}

func TestFinal(t *testing.T) {
	cases := []struct {
		ds   []Decision
		want bool
	}{
		{[]Decision{NotSampled, Sampled}, true},
		{[]Decision{Sampled, Dropped}, false},
		{[]Decision{Sampled, InvertNotSampled}, false},
		{[]Decision{InvertSampled, NotSampled}, true},
		{[]Decision{NotSampled, Skipped}, false},
		{nil, false},
	}
	for _, tc := range cases {
		if got := Final(tc.ds); got != tc.want {
			t.Errorf("%v: %v, want %v", tc.ds, got, tc.want)
		}
	}
}

func TestParseForms(t *testing.T) {
	collector := `
processors:
  batch: {}
  tail_sampling/main:
    decision_wait: 10s
    policies:
      - {name: errors, type: status_code, status_code: {status_codes: [ERROR]}}
`
	body := "decision_wait: 5s\npolicies:\n  - {name: all, type: always_sample}\n"
	for _, y := range []string{collector, body} {
		if ps, err := Parse(y); err != nil || len(ps) != 1 {
			t.Errorf("%q: %v %v", y, ps, err)
		}
	}
	bad := map[string]string{
		"":                           "no policies",
		"a: [":                       "invalid YAML",
		"just text":                  "expected a mapping",
		"x: 1":                       "neither policies nor processors",
		"processors: {batch: {}}":    "no tail_sampling",
		"policies: []":               "empty",
		"policies: [null]":           "empty",
		"policies: 3":                "policies:",
		"- {name: a, type: nope}":    "unknown policy type",
		"- {name: a, type: latency}": "needs a latency",
		"- {name: a, type: status_code, status_code: {status_codes: [BAD]}}":                                           "unknown status code",
		"- {name: a, type: string_attribute, string_attribute: {key: k, values: ['('], enabled_regex_matching: true}}": "value",
		"- {name: a, type: and, and: {and_sub_policy: [{name: b, type: nope}]}}":                                       "sub-policy",
		"- {name: a, type: and, and: {and_sub_policy: [null]}}":                                                        "empty sub-policy",
		"- {name: a, type: not}":                                                "needs a not",
		"- {name: a, type: drop, drop: {}}":                                     "needs a drop",
		"- {name: a, type: ottl_condition, ottl_condition: {span: ['bad ==']}}": "",
	}
	for y, want := range bad {
		if _, err := Parse(y); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", y, err, want)
		}
	}
	for _, typ := range []string{
		"numeric_attribute", "probabilistic", "string_attribute", "boolean_attribute",
		"span_count", "trace_state", "ottl_condition", "and",
	} {
		if _, err := Parse("- {name: a, type: " + typ + "}"); err == nil {
			t.Errorf("%s without config: no error", typ)
		}
	}
}

func records(t *testing.T, reqs ...*coltracepb.ExportTraceServiceRequest) []*capture.Record {
	t.Helper()
	m := capture.NewManager(100, "")
	req := flow.NewRequest(model.Traces, "grpc", "", "", 0, 0)
	for _, r := range reqs {
		model.WalkTraces(r, func(v *model.View) { m.Offer(v, req) })
	}
	s, err := m.Session(capture.TailID(model.Traces))
	if err != nil {
		t.Fatal(err)
	}
	return s.Find(capture.Query{Limit: 1000}).Items
}

func TestSimulate(t *testing.T) {
	ps, err := Parse(`
- {name: errors, type: status_code, status_code: {status_codes: [ERROR]}}
- {name: limit, type: rate_limiting, rate_limiting: {spans_per_second: 1}}
`)
	if err != nil {
		t.Fatal(err)
	}
	orphan := testutil.Span(3, 9, 8, "child only", server, 1, false)
	recs := records(t, slowError().Request, fastOK().Request, testutil.Traces("cart", orphan))
	rep, err := Simulate(ps, recs, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Traces != 3 || rep.Spans != 4 || rep.SampledTraces != 1 || rep.SampledSpans != 2 || len(rep.Items) != 3 {
		t.Fatalf("report %+v", rep)
	}
	if rep.Policies[0].Decisions[Sampled] != 1 || rep.Policies[1].Decisions[Skipped] != 3 {
		t.Errorf("policies %+v", rep.Policies)
	}
	if len(rep.Warnings) != 2 || !strings.Contains(rep.Warnings[1], "1 of 3 traces") {
		t.Errorf("warnings %v", rep.Warnings)
	}
	only, _ := Simulate(ps, recs, Options{Only: "sampled", Limit: 5})
	if len(only.Items) != 1 || only.Items[0].Root != "GET /pay" || only.Items[0].Service != "checkout" ||
		only.Items[0].DurationMs != 1500 || only.Items[0].Partial {
		t.Errorf("sampled only %+v", only.Items)
	}
	none, _ := Simulate(ps, recs, Options{Only: "not_sampled", Limit: 1})
	if len(none.Items) != 1 || none.Items[0].Sampled {
		t.Errorf("not sampled %+v", none.Items)
	}
}

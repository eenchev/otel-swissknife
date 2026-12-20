package contract

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/bundle"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
	tu "github.com/eenchev/otel-swissknife/internal/testutil"
)

const example = "../../examples/contracts/"

func items(msgs ...proto.Message) []Item {
	out := make([]Item, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, walk(m, "test")...)
	}
	return out
}

func mustParse(t *testing.T, src string) *Contract {
	t.Helper()
	c, err := parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func mustCheck(t *testing.T, c *Contract, it []Item) Result {
	t.Helper()
	res, err := Check(c, it)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func rule(t *testing.T, res Result, name string) RuleResult {
	t.Helper()
	for _, r := range res.Rules {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("no rule %q", name)
	return RuleResult{}
}

func server(method string, attrs ...string) *tracepb.Span {
	kvs := tu.Str("http.request.method", method)
	sp := tu.Span(1, 2, 0, method+" /x", tracepb.Span_SPAN_KIND_SERVER, 5, false, kvs)
	for i := 0; i+1 < len(attrs); i += 2 {
		sp.Attributes = append(sp.Attributes, tu.Str(attrs[i], attrs[i+1]))
	}
	return sp
}

func TestRules(t *testing.T) {
	c := mustParse(t, `
name: t
rules:
  - name: req
    signal: traces
    require: [resource.service.name, attributes.http.route]
  - name: forbid
    signal: traces
    severity: warning
    forbid: [attributes.user.email]
  - name: types
    signal: traces
    types: {attributes.http.route: int}
  - name: allow
    signal: traces
    allow: [attributes.http.*]
  - name: expect
    signal: traces
    when: [{field: kind, op: eq, value: server}]
    expect: [{field: name, op: regex, value: "^GET "}, {field: attributes.http.request.method, op: in, values: [GET]}]
  - name: card
    signal: traces
    cardinality: [{field: attributes.http.route, max: 1}, {field: series, max: 5, per: name}]
  - name: min
    signal: traces
    when: [{field: service, op: eq, value: other}]
    min_items: 1
  - name: logs
    signal: logs
    require: [resource.service.name]
`)
	in := items(tu.Traces("shop",
		server("GET", "http.route", "/a"),
		server("POST", "http.route", "/b", "user.email", "x@y"),
		server("GET"),
	))
	res := mustCheck(t, c, in)
	if res.Passed || res.Warnings != 1 || res.Items != 3 {
		t.Fatalf("result = %+v", res)
	}
	want := map[string][2]int{ // status fail? violations
		"req": {1, 1}, "forbid": {1, 1}, "types": {1, 2}, "allow": {1, 1}, "expect": {1, 2},
		"card": {1, 1}, "min": {1, 1}, "logs": {0, 0},
	}
	for name, w := range want {
		r := rule(t, res, name)
		if (r.Status == StatusFail) != (w[0] == 1) || r.Violations != w[1] {
			t.Errorf("%s: status %s, %d violations; want %v", name, r.Status, r.Violations, w)
		}
	}
	if r := rule(t, res, "logs"); r.Status != StatusSkip {
		t.Errorf("logs: %s, want skip", r.Status)
	}
	ex := rule(t, res, "expect").Problems
	if ex[0].Detail != `is "POST /x", want regex ^GET ` || ex[1].Detail != `is "POST", want in [GET]` {
		t.Errorf("expect examples = %+v", ex)
	}
	if ps := rule(t, res, "types").Problems; len(ps) != 1 || ps[0].Count != 2 || !strings.HasSuffix(ps[0].Line(), "(2 times, first shown)") {
		t.Errorf("types problems = %+v", ps)
	}
	if v := rule(t, res, "types").Problems[0]; v.Service != "shop" || v.TraceID == "" || v.Source != "test" {
		t.Errorf("violation = %+v", v)
	}
	if d := rule(t, res, "card").Problems[0].Detail; d != "has 2 distinct values, max 1" {
		t.Errorf("cardinality = %q", d)
	}
}

func TestPassAndWarnings(t *testing.T) {
	c := mustParse(t, `{"rules":[{"name":"w","signal":"traces","severity":"warning","require":["attributes.nope"]}]}`)
	res := mustCheck(t, c, items(tu.Traces("s", server("GET"))))
	if !res.Passed || res.Warnings != 1 || res.Errors != 0 {
		t.Errorf("result = %+v", res)
	}
}

func TestParseErrors(t *testing.T) {
	for _, src := range []string{
		``,
		`version: 2
rules: [{signal: traces}]`,
		`rules: []`,
		`rules: [{signal: nope}]`,
		`rules: [{signal: traces, severity: info}]`,
		`rules: [{signal: traces, min_items: -1}]`,
		`rules: [{signal: traces, types: {name: int}}]`,
		`rules: [{signal: traces, types: {attributes.a: float}}]`,
		`rules: [{signal: traces, allow: [name]}]`,
		`rules: [{signal: traces, allow: ["attributes.["]}]`,
		`rules: [{signal: traces, cardinality: [{field: name, max: 0}]}]`,
		`rules: [{signal: traces, cardinality: [{field: nope, max: 1}]}]`,
		`rules: [{signal: traces, cardinality: [{field: name, max: 1, per: nope}]}]`,
		`rules: [{signal: traces, require: [nope]}]`,
		`rules: [{signal: traces, forbid: [nope]}]`,
		`rules: [{signal: traces, expect: [{field: name, op: what}]}]`,
		`rules: [{signal: traces, when: [{field: nope}]}]`,
		`rules: [{name: a, signal: traces}, {name: a, signal: traces}]`,
		`rules: [{signal: traces, unknown: 1}]`,
	} {
		if _, err := parse([]byte(src)); err == nil {
			t.Errorf("no error for %q", src)
		}
	}
}

func TestRead(t *testing.T) {
	one, _ := otlpjson.Marshal(tu.Traces("a", server("GET")))
	logs, _ := otlpjson.Marshal(tu.Logs("b", 9, "hi", "there"))
	metrics, _ := otlpjson.Marshal(tu.Gauge("c", "g", 3))
	lines := string(one) + "\n" + string(logs) + "\n" + string(metrics) + "\n"
	got, err := Read(strings.NewReader(lines), "f")
	if err != nil || len(got) != 6 {
		t.Fatalf("got %d items, %v", len(got), err)
	}
	for _, bad := range []string{`{"a":1}`, `{`, `{"resourceSpans":5}`, `{"format":"otel-swissknife-bundle","version":9}`} {
		if _, err := Read(strings.NewReader(bad), "f"); err == nil {
			t.Errorf("no error for %s", bad)
		}
	}
}

func TestReadBundle(t *testing.T) {
	m := capture.NewManager(10, "")
	model.Walk(tu.Traces("svc", server("GET"), server("PUT")), func(v *model.View) { m.Offer(v, nil) })
	sess, err := m.Session(capture.TailID(model.Traces))
	if err != nil {
		t.Fatal(err)
	}
	b, err := bundle.Make(sess, bundle.Options{})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Read(bytes.NewReader(data), "b.json")
	if err != nil || len(got) != 2 || got[0].Seq == 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func run(t *testing.T, stdin string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = Main(args, strings.NewReader(stdin), &out, &errb)
	return code, out.String(), errb.String()
}

func TestMainExamples(t *testing.T) {
	contract := example + "checkout.yaml"
	good := []string{example + "fixtures/traces.json", example + "fixtures/metrics.json"}
	code, out, errs := run(t, "", append([]string{"check", "-contract", contract}, good...)...)
	if code != ExitPass || !strings.Contains(out, `Contract "checkout" PASSED`) {
		t.Fatalf("good fixtures: %d\n%s%s", code, out, errs)
	}
	bad := example + "fixtures/bad-traces.json"
	code, out, _ = run(t, "", "check", "-contract", contract, bad)
	if code != ExitFail || !strings.Contains(out, "FAIL  HTTP server spans") || !strings.Contains(out, "SKIP") {
		t.Fatalf("bad fixture: %d\n%s", code, out)
	}
	code, out, _ = run(t, "", "check", "-contract", contract, "-format", "junit", bad)
	if code != ExitFail || !strings.Contains(out, `<testsuite name="checkout" tests="5" failures="2" skipped="1">`) ||
		!strings.Contains(out, "<system-out><![CDATA[warning:") {
		t.Fatalf("junit: %d\n%s", code, out)
	}
	data, _ := os.ReadFile(bad)
	code, out, _ = run(t, string(data), "check", "-contract", contract, "-format", "json", "-")
	var res []Result
	if code != ExitFail || json.Unmarshal([]byte(out), &res) != nil || len(res) != 1 || res[0].Errors != 2 {
		t.Fatalf("json: %d\n%s", code, out)
	}
}

func TestMainStrict(t *testing.T) {
	dir := t.TempDir()
	c := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(c, []byte(`rules: [{signal: traces, severity: warning, forbid: [attributes.http.request.method]}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	in := example + "fixtures/traces.json"
	if code, out, _ := run(t, "", "check", "-contract", c, in); code != ExitPass || !strings.Contains(out, `"`+c+`"`) {
		t.Errorf("not strict: %d %s", code, out)
	}
	if code, _, _ := run(t, "", "check", "-strict", "-contract", c, in); code != ExitFail {
		t.Errorf("strict: %d", code)
	}
}

func TestMainErrors(t *testing.T) {
	c := example + "checkout.yaml"
	in := example + "fixtures/traces.json"
	for _, args := range [][]string{
		{},
		{"lint"},
		{"check", "-nope"},
		{"check", in},
		{"check", "-contract", c},
		{"check", "-contract", c, "-format", "xml", in},
		{"check", "-contract", c, "-proxy", "http://x"},
		{"check", "-contract", c, "missing.json"},
		{"check", "-contract", "missing.yaml", in},
		{"check", "-contract", in, in},
		{"check", "-contract", c, "-proxy", "ftp://x", "-capture", "tail-traces"},
	} {
		if code, _, _ := run(t, "", args...); code != ExitUsage {
			t.Errorf("%v: exit %d, want %d", args, code, ExitUsage)
		}
	}
}

func TestMainProxy(t *testing.T) {
	m := capture.NewManager(10, "")
	model.Walk(tu.Traces("checkout", server("GET")), func(v *model.View) { m.Offer(v, nil) })
	sess, _ := m.Session(capture.TailID(model.Traces))
	b, _ := bundle.Make(sess, bundle.Options{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pw, _ := r.BasicAuth()
		switch {
		case user != "u" || pw != "p":
			http.Error(w, "no", http.StatusUnauthorized)
		case r.URL.Path != "/api/v1/captures/tail-traces/bundle" || r.URL.Query().Get("redact") != "false":
			http.NotFound(w, r)
		default:
			if err := json.NewEncoder(w).Encode(b); err != nil {
				t.Error(err)
			}
		}
	}))
	defer srv.Close()
	c := example + "checkout.yaml"
	authed := strings.Replace(srv.URL, "http://", "http://u:p@", 1)
	code, out, errs := run(t, "", "check", "-contract", c, "-proxy", authed, "-capture", "tail-traces")
	if code != ExitFail || !strings.Contains(out, "capture tail-traces") {
		t.Fatalf("proxy: %d\n%s%s", code, out, errs)
	}
	if code, _, errs := run(t, "", "check", "-contract", c, "-proxy", srv.URL, "-capture", "tail-traces"); code != ExitUsage ||
		!strings.Contains(errs, "401") {
		t.Errorf("no auth: %d %s", code, errs)
	}
}

func TestJSONLogs(t *testing.T) {
	c := mustParse(t, `version: 1
rules:
  - name: log bodies are JSON
    signal: logs
    severity: warning
    expect:
      - {field: body, op: json}
`)
	in := items(tu.Logs("svc", 9, `{"msg":"ok"}`, "plain text"))
	r := rule(t, mustCheck(t, c, in), "log bodies are JSON")
	if r.Status != "fail" || r.Failed != 1 || len(r.Problems) != 1 ||
		r.Problems[0].Detail != `is "plain text", want json` {
		t.Fatalf("got %+v", r)
	}
}

func TestMainJSONLogs(t *testing.T) {
	args := []string{"check", "-contract", example + "json-logs.yaml", example + "fixtures/logs.json"}
	code, out, errs := run(t, "", args...)
	if code != ExitPass || !strings.Contains(out, "1 warning") || !strings.Contains(out, `is "charge failed`) {
		t.Fatalf("json logs: %d\n%s%s", code, out, errs)
	}
	code, _, _ = run(t, "", append([]string{"check", "-strict"}, args[1:]...)...)
	if code != ExitFail {
		t.Fatalf("strict: %d", code)
	}
}

// parse reads a contract without registries.
func parse(data []byte) (*Contract, error) { return ParseWith(data, Options{}) }

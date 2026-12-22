package lint

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

const good = `receivers:
  otlp:
    protocols:
      grpc: { endpoint: 0.0.0.0:4317 }
processors:
  batch:
  transform:
    error_mode: ignore
    trace_statements:
      - set(span.attributes["env"], "prod")
      - context: resource
        statements:
          - set(attributes["team"], "a")
  filter:
    traces:
      span:
        - attributes["http.route"] == "/health"
exporters:
  otlp:
    endpoint: backend:4317
  debug:
connectors:
  spanmetrics:
service:
  pipelines:
    traces:
      receivers: [otlp]
      processors: [batch, transform, filter]
      exporters: [otlp, spanmetrics]
    metrics:
      receivers: [spanmetrics]
      exporters: [debug]
`

func TestGood(t *testing.T) {
	if d := Lint(good); len(d) != 0 {
		t.Errorf("findings in a good config: %+v", d)
	}
}

// find returns the finding on line whose message contains text.
func find(ds []Diagnostic, line int, text string) *Diagnostic {
	for i, d := range ds {
		if d.Line == line && strings.Contains(d.Message, text) {
			return &ds[i]
		}
	}
	return nil
}

func TestFindings(t *testing.T) {
	src := `receivers:
  otlp:
  zipkin/1:
processors:
  transform:
    error_mode: loud
    log_statements:
      - set(attributes["a"], Nope())
  memory_limiter:
    ballast_size_mib: 100
  filter:
    spans:
      include: {}
    metrics:
      include: {}
      datapoint:
        - value_double >
exporters:
  logging:
  otlphttp:
  otlp:
    endpoint: $HOST
extensions:
  memory_ballast:
bogus: 1
service:
  extensions: [health_check]
  telemetry:
    metrics:
      address: :8888
  pipelines:
    traces:
      receivers: [otlp, otlp, nope]
      processors: [transform]
    events:
      exporters: [x]
    logs:
      receivers: [otlp]
      exporters: [otlphttp]
      extra: 1
`
	ds := Lint(src)
	want := []struct {
		line int
		sev  string
		text string
	}{
		{2, Error, "needs protocols"},
		{3, Warning, "no pipeline uses"},
		{6, Error, "error_mode"},
		{8, Error, `undefined function "Nope"`},
		{10, Warning, "ballast_size_mib"},
		{12, Warning, "spans include/exclude"},
		{15, Warning, "include/exclude syntax"},
		{17, Error, "invalid syntax"},
		{19, Warning, "logging exporter was removed"},
		{20, Error, "needs an endpoint"},
		{22, Warning, "${env:HOST}"},
		{24, Warning, "memory_ballast extension"},
		{24, Warning, "service.extensions does not list it"},
		{25, Error, "unknown section"},
		{27, Error, `"health_check" is not defined`},
		{30, Warning, "address is deprecated"},
		{32, Error, "needs exporters"},
		{33, Error, "two times"},
		{33, Error, `"nope" is not defined`},
		{35, Error, "not a pipeline id"},
		{40, Error, "unknown pipeline key"},
	}
	for _, w := range want {
		d := find(ds, w.line, w.text)
		if d == nil {
			t.Errorf("line %d: no finding %q", w.line, w.text)
			continue
		}
		if d.Severity != w.sev {
			t.Errorf("line %d %q: severity %s", w.line, w.text, d.Severity)
		}
	}
	if t.Failed() {
		for _, d := range ds {
			t.Logf("%d:%d-%d %s %s", d.Line, d.Col, d.EndCol, d.Severity, d.Message)
		}
	}
	// The OTTL finding covers the statement, from its first character to
	// the end of the line.
	d := find(ds, 8, "Nope")
	if d.Col != 9 || d.EndCol != 37 {
		t.Errorf("range %d-%d", d.Col, d.EndCol)
	}
}

func TestBroken(t *testing.T) {
	for src, text := range map[string]string{
		"":                    "empty",
		"a: [1,\n":            "did not find",
		"- 1\n":               "must be a mapping",
		"receivers: 1\n":      "must be a mapping",
		"receivers:\n  -x:\n": "not a component id",
		"exporters:\n  otlp:\n    endpoint: \"\"\nservice:\n  pipelines:\n    traces:\n      receivers: x\n": "must be a list",
		"receivers: {}\n":    "no service section",
		"service:\n  x: 1\n": "unknown service key",
		"service: {}\n":      "no pipelines",
	} {
		ds := Lint(src)
		found := false
		for _, d := range ds {
			found = found || strings.Contains(d.Message, text)
		}
		if !found {
			t.Errorf("%q: no finding %q in %+v", src, text, ds)
		}
	}
}

// Env refs are for the Collector that runs the config: the lint does not
// expand them or ask if they are set.
func TestLintEnvRefsOfTheCollector(t *testing.T) {
	src := `receivers:
  otlp:
    protocols:
      grpc:
        endpoint: ${env:OTLP_LISTEN}
exporters:
  otlp:
    endpoint: ${env:BACKEND}
    headers: { authorization: "Bearer ${env:TOKEN}" }
  otlphttp:
    endpoint: ${BACKEND_HTTP:-http://localhost:4318}
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [otlp, otlphttp]
`
	if ds := Lint(src); len(ds) != 0 {
		t.Errorf("env refs give findings: %+v", ds)
	}
}

// The linter reads anchors, aliases and merge keys as the Collector does.
func TestAliases(t *testing.T) {
	src := `receivers:
  otlp:
    protocols: &protocols
      grpc: {endpoint: 0.0.0.0:4317}
  otlp/2:
    protocols: *protocols
exporters:
  otlphttp/a: &common
    endpoint: http://localhost:4318
    compression: gzip
  otlphttp/b: *common
  otlphttp/c:
    <<: *common
    compression: zstd
service:
  pipelines:
    traces: &traces
      receivers: [otlp, otlp/2]
      exporters: [otlphttp/a, otlphttp/b, otlphttp/c]
    logs: *traces
`
	for _, d := range Lint(src) {
		t.Errorf("%+v", d)
	}
	ds := Lint(strings.Replace(src, "compression: gzip", "compressionn: gzip", 1))
	if len(ds) != 3 || ds[0].Line != 10 || ds[2].Line != 10 { // one for each exporter
		t.Errorf("a wrong key in an anchor: %+v", ds)
	}
	if ds, err := LintFor(src, Distributions()[0]); err != nil || slices.ContainsFunc(ds, func(d Diagnostic) bool { return d.Severity == Error }) {
		t.Errorf("target: %v, %v", ds, err)
	}
}

// Aliases of aliases and an anchor that holds itself end soon.
func TestAliasLimits(t *testing.T) {
	var b strings.Builder
	b.WriteString("a0: &a0 [x, x, x, x, x, x, x, x, x, x]\n")
	for i := 1; i < 12; i++ {
		fmt.Fprintf(&b, "a%d: &a%d [%s*a%d]\n", i, i, strings.Repeat(fmt.Sprintf("*a%d, ", i-1), 9), i-1)
	}
	start := time.Now()
	Lint(b.String())
	Lint("receivers: &r\n  otlp: *r\n")
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %s", d)
	}
}

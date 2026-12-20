package lint

import (
	"os"
	"strings"
	"testing"
)

// schemaFindings gives the field schema warnings of a config.
func schemaFindings(t *testing.T, src string) []Diagnostic {
	t.Helper()
	var out []Diagnostic
	for _, d := range Lint(src) {
		if strings.Contains(d.Message, "(Collector ") {
			out = append(out, d)
		}
	}
	return out
}

func TestFieldSchemaLoads(t *testing.T) {
	s, err := FieldSchema()
	if err != nil {
		t.Fatal(err)
	}
	if s.Version == "" || len(s.Components) < 200 {
		t.Fatalf("schema %s has %d components", s.Version, len(s.Components))
	}
	for _, key := range []string{"receivers/otlp", "exporters/otlp_grpc", "processors/batch", "exporters/debug"} {
		if s.Components[key] == nil {
			t.Errorf("no schema for %s", key)
		}
	}
	if s.Aliases["exporters/otlp"] != "exporters/otlp_grpc" {
		t.Errorf("alias otlp: %q", s.Aliases["exporters/otlp"])
	}
	for k, n := range s.Defs {
		if n.Ref != "" {
			if _, ok := s.Defs[n.Ref]; !ok {
				t.Errorf("%s refers to the missing %s", k, n.Ref)
			}
		}
	}
}

const schemaPipelines = `
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [otlp]
`

func TestFieldSchemaFindings(t *testing.T) {
	src := `receivers:
  otlp:
    protocols:
      grpc:
        endpoint: 4317
        include_metadata: "true"
        read_buffer_size: "524288"
        bogus_key: 1
      htttp: {}
exporters:
  otlp:
    endpoint: collector:4317
    timeout: soon
    retry_on_failure:
      enabled: yes
  debug:
    sampling_initial: [1]
` + schemaPipelines
	want := []struct {
		line int
		text string
	}{
		{5, `otlp: protocols.grpc.endpoint: the Collector wants a string here, not an integer`},
		{6, `include_metadata: the Collector wants a boolean here, not a string`},
		{7, `read_buffer_size: the Collector wants an integer here, not a string`},
		{8, `unknown key "bogus_key"`},
		{9, `otlp: protocols: unknown key "htttp": did you mean "http"?`},
		{13, `"soon" is not a duration`},
		{15, `enabled: the Collector wants a boolean here, not a string`},
		{17, `debug: sampling_initial: the Collector wants an integer value here, not a list`},
	}
	got := schemaFindings(t, src)
	if len(got) != len(want) {
		t.Fatalf("findings: %+v", got)
	}
	for i, w := range want {
		if got[i].Line != w.line || !strings.Contains(got[i].Message, w.text) || got[i].Severity != Warning {
			t.Errorf("%d: got %+v, want line %d %q", i, got[i], w.line, w.text)
		}
	}
}

func TestFieldSchemaAccepts(t *testing.T) {
	src := `receivers:
  otlp:
    protocols:
      grpc:
        endpoint: ${env:ENDPOINT}
        read_buffer_size: 524288
      http:
        endpoint: 0.0.0.0:4318
  kafka_metrics:
    brokers: a:9092,b:9092
    scrapers: [brokers]
  unknown_receiver:
    anything: 1
processors:
  cumulative_to_delta:
    initial_value: auto
  transform:
    trace_statements:
      - set(span.name, "x")
  batch:
    timeout: 1000000000
    send_batch_size: 10.0
exporters:
  otlp:
    endpoint: collector:4317
    headers:
      x-api-key: secret
    tls:
      insecure: true
  tinybird:
    endpoint: https://api.tinybird.co
    token: t
    traces::datasource: traces
  load_balancing/null:
` + schemaPipelines
	if got := schemaFindings(t, src); len(got) != 0 {
		t.Errorf("findings in a good config: %+v", got)
	}
}

func TestFieldSchemaNestedKeyPath(t *testing.T) {
	src := "exporters:\n  tinybird:\n    traces::bogus: x\n" + schemaPipelines
	got := schemaFindings(t, src)
	if len(got) != 1 || !strings.Contains(got[0].Message, `tinybird: traces: unknown key "bogus"`) {
		t.Errorf("got %+v", got)
	}
}

func TestFieldSchemaSkipsLinesWithFindings(t *testing.T) {
	// The memory_limiter rule warns about ballast_size_mib already.
	src := "processors:\n  memory_limiter:\n    ballast_size_mib: 1\n" + schemaPipelines
	n := 0
	for _, d := range Lint(src) {
		if d.Line == 3 {
			n++
		}
	}
	if n != 1 {
		t.Errorf("findings on line 3: %d", n)
	}
}

func TestEditDistanceHint(t *testing.T) {
	props := map[string]*SchemaNode{"endpoint": {}, "timeout": {}}
	if h := hint("endpiont", props); !strings.Contains(h, `"endpoint"`) {
		t.Errorf("hint %q", h)
	}
	if h := hint("something", props); h != "" {
		t.Errorf("hint %q", h)
	}
}

// TestFieldSchemaRealCollector checks that a config that a real
// Collector accepts gives no field schema findings (OSK_OTELCOL_CONTRIB).
func TestFieldSchemaRealCollector(t *testing.T) {
	bin := os.Getenv("OSK_OTELCOL_CONTRIB")
	if bin == "" {
		t.Skip("set OSK_OTELCOL_CONTRIB to an otelcol-contrib binary")
	}
	src := `receivers:
  otlp:
    protocols:
      grpc:
      http:
  docker_stats:
    metrics:
      container.state.health.status:
        enabled: true
  kafka_metrics:
    brokers: a:9092
    scrapers: [brokers]
processors:
  cumulative_to_delta:
    initial_value: auto
  batch:
    timeout: 2s
exporters:
  otlp:
    endpoint: collector:4317
    headers:
      a: b
service:
  pipelines:
    metrics:
      receivers: [otlp, docker_stats, kafka_metrics]
      processors: [cumulative_to_delta, batch]
      exporters: [otlp]
`
	if got := schemaFindings(t, src); len(got) != 0 {
		t.Errorf("schema findings: %+v", got)
	}
	ds, err := (Validator{Binary: bin}).Validate(t.Context(), src)
	if err != nil || len(ds) != 0 {
		t.Errorf("otelcol validate: %+v %v", ds, err)
	}
}

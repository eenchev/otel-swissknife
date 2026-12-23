package colgen

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/lint"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// genFrom loads a proxy config and makes the Collector config. It fails on a
// lint error.
func genFrom(t *testing.T, src string) (res Result, m map[string]any) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	res = Generate(cfg)
	for _, d := range res.Diagnostics {
		if d.Severity == lint.Error {
			t.Errorf("line %d: %s\n%s", d.Line, d.Message, res.YAML)
		}
	}
	if err := yaml.Unmarshal([]byte(res.YAML), &m); err != nil {
		t.Fatal(err)
	}
	return res, m
}

// at walks a decoded YAML document by keys.
func at(m any, keys ...string) any {
	for _, k := range keys {
		mm, ok := m.(map[string]any)
		if !ok {
			return nil
		}
		m = mm[k]
	}
	return m
}

func hasNote(r Result, part string) bool {
	for _, n := range r.Notes {
		if strings.Contains(n, part) {
			return true
		}
	}
	return false
}

func TestReceiversAndExporters(t *testing.T) {
	res, m := genFrom(t, `
receivers:
  grpc: {listen: "0.0.0.0:4317"}
  http: {enabled: false, listen: "0.0.0.0:4318"}
  arrow: {listen: "0.0.0.0:4319"}
  jaeger_compact: {listen: "0.0.0.0:6831"}
  jaeger_binary: {listen: "0.0.0.0:6832"}
response_mode: async
destinations:
  - name: vendor
    protocol: http/json
    endpoint: api.vendor.example/otlp
    headers: {api-key: real-secret}
    compression: zstd
    tls: {ca_file: /ca.pem, insecure_skip_verify: true}
    retry: {enabled: true}
    signals: [traces, metrics, logs, profiles]
  - name: traces-only
    protocol: http/protobuf
    endpoint: http://tempo:4318/v1/traces
    signals: [traces]
  - name: arrow
    type: arrow
    endpoint: gw:4317
    tls: {insecure: true}
    signals: [metrics]
  - name: void
    type: blackhole
    faults: {error_percent: 10}
    forward_headers: [x-tenant]
captures:
  - {name: c, signal: traces}
`)
	if strings.Contains(res.YAML, "real-secret") {
		t.Fatal("secret in the config")
	}
	checks := map[string]any{
		"otlp grpc":       at(m, "receivers", "otlp", "protocols", "grpc", "endpoint"),
		"otelarrow":       at(m, "receivers", "otelarrow", "protocols", "grpc", "endpoint"),
		"jaeger compact":  at(m, "receivers", "jaeger", "protocols", "thrift_compact", "endpoint"),
		"jaeger binary":   at(m, "receivers", "jaeger", "protocols", "thrift_binary", "endpoint"),
		"http endpoint":   at(m, "exporters", "otlphttp/vendor", "endpoint"),
		"http encoding":   at(m, "exporters", "otlphttp/vendor", "encoding"),
		"header":          at(m, "exporters", "otlphttp/vendor", "headers", "api-key"),
		"compression":     at(m, "exporters", "otlphttp/vendor", "compression"),
		"skip verify":     at(m, "exporters", "otlphttp/vendor", "tls", "insecure_skip_verify"),
		"retry":           at(m, "exporters", "otlphttp/vendor", "retry_on_failure", "enabled"),
		"queue":           at(m, "exporters", "otlphttp/vendor", "sending_queue", "enabled"),
		"traces endpoint": at(m, "exporters", "otlphttp/traces-only", "traces_endpoint"),
		"arrow insecure":  at(m, "exporters", "otelarrow/arrow", "tls", "insecure"),
		"nop":             at(m, "exporters", "nop/void"),
	}
	want := map[string]any{
		"otlp grpc": "0.0.0.0:4317", "otelarrow": "0.0.0.0:4319", "jaeger compact": "0.0.0.0:6831",
		"jaeger binary": "0.0.0.0:6832", "http endpoint": "https://api.vendor.example/otlp", "http encoding": "json",
		"header": "${env:VENDOR_API_KEY}", "compression": "zstd", "skip verify": true, "retry": true, "queue": true,
		"traces endpoint": "http://tempo:4318/v1/traces", "arrow insecure": true, "nop": map[string]any{},
	}
	for k, v := range want {
		if got := checks[k]; !equal(got, v) {
			t.Errorf("%s: got %v, want %v", k, got, v)
		}
	}
	if at(m, "receivers", "otlp", "protocols", "http") != nil {
		t.Error("the disabled HTTP receiver is in the config")
	}
	if p := at(m, "service", "pipelines", "profiles", "exporters"); !equal(p, []any{"otlphttp/vendor", "nop/void"}) {
		t.Errorf("profiles exporters %v", p)
	}
	if p := at(m, "service", "pipelines", "traces", "receivers"); !equal(p, []any{"jaeger", "otelarrow", "otlp"}) {
		t.Errorf("traces receivers %v", p)
	}
	for _, n := range []string{"VENDOR_API_KEY", "fault injection", "x-tenant", "Captures", "profilesSupport", "black hole"} {
		if !hasNote(res, n) {
			t.Errorf("no note about %s: %v", n, res.Notes)
		}
	}
}

func equal(a, b any) bool {
	x, _ := yaml.Marshal(a)
	y, _ := yaml.Marshal(b)
	return bytes.Equal(x, y)
}

func TestProcessorsAndSampling(t *testing.T) {
	res, m := genFrom(t, `
destinations:
  - {name: main, endpoint: "c:4317", tls: {insecure: true}}
processors:
  - {name: tag, type: transform, signal: traces, statements: ['set(span.attributes["a"], "b")']}
  - {type: filter, signal: logs, conditions: ['log.severity_number < 9']}
  - {name: res, type: filter, signal: traces, context: resource, conditions: ['resource.attributes["x"] == "y"']}
  - {name: off, type: transform, signal: metrics, statements: ['set(metric.name, "x")'], enabled: false}
  - {name: dp, type: filter, signal: metrics, context: metric, conditions: ['metric.name == "x"']}
sampling:
  head: {sampling_percentage: 20}
  tail:
    policies:
      - {name: errors, type: status_code, status_code: {status_codes: [ERROR]}}
`)
	if got := at(m, "processors", "transform/tag", "trace_statements"); !equal(got, []any{map[string]any{
		"context": "span", "statements": []any{`set(span.attributes["a"], "b")`},
	}}) {
		t.Errorf("transform: %v", got)
	}
	if got := at(m, "processors", "filter/filter-2", "logs", "log_record"); !equal(got, []any{"log.severity_number < 9"}) {
		t.Errorf("filter: %v", got)
	}
	if got := at(m, "processors", "filter/dp", "metrics", "metric"); got == nil {
		t.Error("no metric filter")
	}
	if at(m, "processors", "filter/res") != nil || !hasNote(res, "resource context") {
		t.Errorf("the resource filter: %v", res.Notes)
	}
	if !hasNote(res, `"off" is disabled`) || !hasNote(res, "hashes the trace ID") {
		t.Errorf("notes: %v", res.Notes)
	}
	want := []any{"transform/tag", "probabilistic_sampler", "tail_sampling"}
	if got := at(m, "service", "pipelines", "traces", "processors"); !equal(got, want) {
		t.Errorf("traces processors %v", got)
	}
	if got := at(m, "processors", "tail_sampling", "decision_wait"); got != "10s" {
		t.Errorf("decision_wait %v", got)
	}
	if got := at(m, "processors", "probabilistic_sampler", "sampling_percentage"); got != 20 {
		t.Errorf("percentage %v", got)
	}
	if got := at(m, "exporters", "otlp/main", "sending_queue", "enabled"); got != false {
		t.Errorf("the primary has a queue: %v", got)
	}
}

func TestBatchingFansOut(t *testing.T) {
	_, m := genFrom(t, `
response_mode: async
destinations:
  - {name: a, endpoint: "a:4317", batch: {enabled: true, max_items: 100, timeout: 1s}}
  - {name: b, endpoint: "b:4317"}
  - {name: c, endpoint: "c:4317", signals: [logs], batch: {enabled: true}}
`)
	if got := at(m, "processors", "batch/a", "send_batch_size"); got != 100 {
		t.Errorf("batch/a %v", got)
	}
	if got := at(m, "service", "pipelines", "traces", "exporters"); !equal(got, []any{"forward/traces"}) {
		t.Errorf("traces exporters %v", got)
	}
	if got := at(m, "service", "pipelines", "traces/a", "processors"); !equal(got, []any{"batch/a"}) {
		t.Errorf("traces/a %v", got)
	}
	if got := at(m, "service", "pipelines", "traces/b", "processors"); got != nil {
		t.Errorf("traces/b %v", got)
	}
	if got := at(m, "connectors", "forward/traces"); got == nil {
		t.Error("no forward connector")
	}
	// Logs go to a and c, which batch in different ways.
	if got := at(m, "service", "pipelines", "logs/c", "processors"); !equal(got, []any{"batch/c"}) {
		t.Errorf("logs/c %v", got)
	}
	// One destination with batching: one pipeline with the processor.
	_, m = genFrom(t, `
destinations:
  - {name: a, endpoint: "a:4317", batch: {enabled: true}}
`)
	if got := at(m, "service", "pipelines", "metrics", "processors"); !equal(got, []any{"batch/a"}) {
		t.Errorf("metrics %v", got)
	}
}

func TestKafkaAndLoadBalancing(t *testing.T) {
	res, m := genFrom(t, `
receivers:
  kafka:
    brokers: [k:9092]
    client_id: osk
    topics: {all: "^otlp.*"}
    sasl: {mechanism: PLAIN, username: u, password: real-password}
destinations:
  - name: k
    type: kafka
    kafka: {brokers: [k:9092], topics: {logs: out_logs}, tls: {ca_file: /ca.pem}}
  - name: lb
    protocol: grpc
    headers: {authorization: real-token}
    load_balance: {dns: "collectors:4317", routing: round_robin}
  - name: lbs
    protocol: http
    load_balance: {endpoints: ["a:4318"], routing: service}
`)
	if strings.Contains(res.YAML, "real-") {
		t.Fatalf("a secret is in the config:\n%s", res.YAML)
	}
	if got := at(m, "receivers", "kafka", "auth", "sasl", "password"); got != "${env:KAFKA_RECEIVER_PASSWORD}" {
		t.Errorf("password %v", got)
	}
	if got := at(m, "receivers", "kafka", "metrics", "topics"); !equal(got, []any{"^otlp.*"}) {
		t.Errorf("topic %v", got)
	}
	if got := at(m, "exporters", "kafka/k", "logs", "topic"); got != "out_logs" {
		t.Errorf("kafka exporter %v", got)
	}
	if got := at(m, "exporters", "loadbalancing/lb", "resolver", "dns"); !equal(got, map[string]any{
		"hostname": "collectors", "port": "4317", "interval": "30s",
	}) {
		t.Errorf("dns %v", got)
	}
	if got := at(m, "exporters", "loadbalancing/lbs", "routing_key"); got != "service" {
		t.Errorf("routing %v", got)
	}
	if got := at(m, "exporters", "loadbalancing/lbs", "resolver", "static", "hostnames"); !equal(got, []any{"a:4318"}) {
		t.Errorf("static %v", got)
	}
	for _, n := range []string{"regex", "finds the signal", "round robin", "over HTTP", "LB_AUTHORIZATION"} {
		if !hasNote(res, n) {
			t.Errorf("no note about %s: %v", n, res.Notes)
		}
	}
}

func TestNoDestinations(t *testing.T) {
	res, m := genFrom(t, `
receivers:
  grpc: {listen: ":4317"}
  http: {listen: ":4318"}
destinations:
  - {name: off, endpoint: "a:4317", enabled: false}
`)
	if got := at(m, "service", "pipelines", "logs", "exporters"); !equal(got, []any{"debug"}) {
		t.Errorf("logs %v", got)
	}
	if !hasNote(res, "no enabled destination") || !hasNote(res, `"off": disabled`) {
		t.Errorf("notes %v", res.Notes)
	}
}

func TestNoReceiver(t *testing.T) {
	cfg := &config.Config{
		Destinations: []config.Destination{{Name: "a", Endpoint: "a:4317", Protocol: "grpc", Signals: []model.Signal{"traces"}}},
		Processors:   []config.Processor{{Name: "p", Type: "transform", Signal: "profiles"}, {Name: "q", Type: "x", Signal: "logs"}},
	}
	res := Generate(cfg)
	for _, n := range []string{"No receiver gives traces", "no OTTL processor", "unknown type"} {
		if !hasNote(res, n) {
			t.Errorf("no note about %s: %v", n, res.Notes)
		}
	}
	if len(res.Diagnostics) == 0 {
		t.Error("an empty config has no lint finding")
	}
}

func TestHelpers(t *testing.T) {
	for in, want := range map[string]string{"a b/c": "a_b_c", "": "_", "ok.1-x": "ok.1-x"} {
		if got := idName(in); got != want {
			t.Errorf("idName(%q) = %q", in, got)
		}
	}
	if got := envRef("1st", "x-key"); got != "${env:OSK_1ST_X_KEY}" {
		t.Errorf("envRef %s", got)
	}
	if h, p := splitHostPort("host"); h != "host" || p != "" {
		t.Errorf("split %s %s", h, p)
	}
	d := &config.Destination{Type: config.TypeKafka, Endpoint: "a:1,b:2", Signals: []model.Signal{"logs"}}
	m := kafkaExporter(d)
	if !equal(m["brokers"], []any{"a:1", "b:2"}) {
		t.Errorf("brokers %v", m["brokers"])
	}
}

// TestLoadBalancingTraceIDHasNoRoutingKey checks that trace ID routing
// leaves routing_key out, because the Collector refuses traceID for metrics.
func TestLoadBalancingTraceIDHasNoRoutingKey(t *testing.T) {
	_, m := genFrom(t, `
destinations:
  - name: lb
    load_balance: {endpoints: ["a:4317", "b:4317"]}
`)
	if got := at(m, "exporters", "loadbalancing/lb", "routing_key"); got != nil {
		t.Errorf("routing_key %v", got)
	}
}

func TestNotesShareText(t *testing.T) {
	res, _ := genFrom(t, `
receivers:
  grpc: {listen: ":4317"}
destinations:
  - {name: a, endpoint: "a:4317", enabled: false}
  - {name: b, endpoint: "b:4317", enabled: false}
`)
	if !hasNote(res, `Destinations "a", "b": disabled`) {
		t.Errorf("notes %v", res.Notes)
	}
	if !strings.Contains(res.YAML, "# Notes:") {
		t.Errorf("no notes header:\n%s", res.YAML)
	}
}

func TestCommentWraps(t *testing.T) {
	got := comment(strings.Repeat("word ", 30))
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "# - word") || !strings.HasPrefix(lines[1], "#   word") {
		t.Errorf("comment %q", got)
	}
	for _, l := range lines {
		if len(l) > commentWidth {
			t.Errorf("line too long: %q", l)
		}
	}
}

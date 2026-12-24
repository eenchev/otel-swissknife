package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
)

func TestLoad(t *testing.T) {
	t.Setenv("OSK_KEY", "secret")
	path := filepath.Join(t.TempDir(), "c.yaml")
	_ = os.WriteFile(path, []byte(`
receivers:
  grpc: { listen: "127.0.0.1:14317" }
destinations:
  - name: a
    endpoint: collector:4317
    headers: { x-api-key: "${env:OSK_KEY}" }
  - name: b
    endpoint: http://collector:4318
    protocol: http
    signals: [traces]
    timeout: 3s
    retry: { enabled: false }
captures:
  - name: errors
    signal: traces
    match: [{ field: error, op: eq, value: "true" }]
    sampling: { mode: percent, percent: 5 }
`), 0o600)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Receivers.GRPC.Listen != "127.0.0.1:14317" || c.Receivers.HTTP.Listen != "0.0.0.0:4318" || c.UI.Listen != "127.0.0.1:8080" {
		t.Errorf("listeners: %+v %+v", c.Receivers, c.UI)
	}
	checkLoadedDestinations(t, c)
	if c.Captures[0].ID == "" || c.Captures[0].Sampling.Percent != 5 {
		t.Errorf("captures: %+v", c.Captures)
	}
	if c.Redacted().Destinations[0].Headers["x-api-key"] != "<redacted>" {
		t.Error("headers not redacted")
	}
}

func checkLoadedDestinations(t *testing.T, c *Config) {
	t.Helper()
	a, b := c.Destinations[0], c.Destinations[1]
	if a.Headers["x-api-key"] != "secret" || !a.Primary || a.Protocol != "grpc" || len(a.Signals) != 3 {
		t.Errorf("destination a: %+v", a)
	}
	if b.Protocol != "http/protobuf" || b.Timeout.D() != 3*time.Second || b.Retry.On(false) {
		t.Errorf("destination b: %+v", b)
	}
	if !(Retry{}).On(false) || (Retry{}).On(true) {
		t.Error("default retry: on for secondaries, off for the primary")
	}
}

func TestBadConfig(t *testing.T) {
	for _, y := range []string{
		"unknown_key: 1",
		"response_mode: sometimes",
		"destinations: [{name: a}]",
		"destinations: [{name: a, endpoint: x, protocol: smtp}]",
		"destinations: [{name: a, endpoint: x}, {name: a, endpoint: y}]",
		"destinations: [{name: a, endpoint: x, primary: true}, {name: b, endpoint: y, primary: true}]",
		"destinations: [{name: a, endpoint: 'https://user:pass@collector:4318', protocol: http}]",
		"destinations: [{name: a, load_balance: {endpoints: ['http://u:p@c1:4318']}, protocol: http}]",
	} {
		path := filepath.Join(t.TempDir(), "c.yaml")
		_ = os.WriteFile(path, []byte(y), 0o600)
		if _, err := Load(path); err == nil {
			t.Errorf("%q: expected an error", y)
		}
	}
}

func TestAddForward(t *testing.T) {
	c := Default()
	if err := c.AddForwards([]string{"grpc://a:4317", "grpcs://b:4317", "http://c:4318", "https://d/otlp"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	d := c.Destinations
	if !d[0].TLS.Insecure || d[1].TLS.Insecure || d[2].Protocol != "http/protobuf" || d[3].Endpoint != "https://d/otlp" || !d[0].Primary {
		t.Errorf("%+v", d)
	}
	if err := c.AddForwards([]string{"ftp://x"}); err == nil {
		t.Error("ftp should be refused")
	}
}

func TestExampleConfig(t *testing.T) {
	t.Setenv("MIRROR_TOKEN", "x")
	c, err := Load("../../examples/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(c.Destinations) != 5 || len(c.Captures) != 4 || c.Destinations[1].Headers["authorization"] != "Bearer x" {
		t.Fatalf("unexpected config: %+v", c)
	}
}

func TestBlackhole(t *testing.T) {
	c := Default()
	if err := errors.Join(c.AddForwards([]string{"blackhole"}), c.Validate()); err != nil {
		t.Fatal(err)
	}
	d := c.Destinations[0]
	if d.Type != TypeBlackhole || d.Protocol != TypeBlackhole || !d.Primary || len(d.Signals) != 4 {
		t.Errorf("black hole destination %+v", d)
	}
	bad := Destination{Name: "x", Type: "nope"}
	if err := bad.Normalize(); err == nil {
		t.Error("unknown type accepted")
	}
}

func TestUIAuth(t *testing.T) {
	cfg, err := parse([]byte(`
ui:
  auth:
    session_secret: "0123456789abcdef0123456789abcdef"
    basic: { users: [{ username: a, password: pw }] }
    oidc:
      issuer: https://idp
      client_id: c
      client_secret: s
      redirect_url: https://ui/auth/callback
      allowed_domains: [example.com]
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.UI.Auth.SessionTTL.D() != 12*time.Hour {
		t.Errorf("ttl %v", cfg.UI.Auth.SessionTTL)
	}
	r := cfg.Redacted().UI.Auth
	if r.SessionSecret != redactedValue || r.Basic.Users[0].Password != redactedValue || r.OIDC.ClientSecret != redactedValue {
		t.Errorf("redacted %+v", r)
	}
	if cfg.UI.Auth.Basic.Users[0].Password != "pw" {
		t.Error("redaction changed the live config")
	}
	for name, body := range map[string]string{
		"empty":        `ui: { auth: {} }`,
		"secret":       `ui: { auth: { session_secret: short, basic: { users: [{ username: a, password: b }] } } }`,
		"no users":     `ui: { auth: { basic: { users: [] } } }`,
		"two secrets":  `ui: { auth: { basic: { users: [{ username: a, password: b, password_hash: c }] } } }`,
		"oidc fields":  `ui: { auth: { oidc: { issuer: x } } }`,
		"oidc allowed": `ui: { auth: { oidc: { issuer: x, client_id: c, redirect_url: r } } }`,
	} {
		if _, err := parse([]byte(body)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestKafkaLog(t *testing.T) {
	cfg, err := parse([]byte(`
role: ingestor
shared_storage: {type: file, dir: d}
kafka_log:
  brokers: [a:9092]
  sasl: {mechanism: PLAIN, username: u, password: p}
`))
	if err == nil {
		err = cfg.Validate()
	}
	if err != nil {
		t.Fatal(err)
	}
	if cfg.KafkaLog.Topic != DefaultKafkaLogTopic {
		t.Errorf("topic %q", cfg.KafkaLog.Topic)
	}
	if got := cfg.Redacted().KafkaLog.SASL.Password; got != redactedValue || cfg.KafkaLog.SASL.Password != "p" {
		t.Errorf("redacted password %q", got)
	}
}

func TestKafka(t *testing.T) {
	cfg, err := parse([]byte(`
receivers:
  kafka:
    brokers: [k:9092]
    sasl: { mechanism: scram-sha-512, username: u, password: p }
destinations:
  - name: out
    type: kafka
    kafka: { brokers: [a:9092, b:9092], encoding: otlp_json, topics: { traces: t } }
`))
	if err != nil {
		t.Fatal(err)
	}
	r := cfg.Receivers.Kafka
	if r.GroupID != "otel-swissknife" || r.InitialOffset != "latest" || r.Topics != DefaultKafkaTopics ||
		r.Encoding != EncodingProto || r.SASL.Mechanism != "SCRAM-SHA-512" {
		t.Errorf("receiver %+v", r)
	}
	d := cfg.Destinations[0]
	if d.Endpoint != "a:9092,b:9092" || d.Protocol != TypeKafka || d.Kafka.Topics.For("logs") != "" || d.Kafka.Topics.For("traces") != "t" || len(d.Signals) != 1 {
		t.Errorf("destination %+v", d)
	}
	if red := cfg.Redacted(); red.Receivers.Kafka.SASL.Password != redactedValue || cfg.Receivers.Kafka.SASL.Password != "p" {
		t.Error("redaction")
	}
	for name, body := range map[string]string{
		"no brokers": `destinations: [{ name: x, type: kafka }]`,
		"encoding":   `receivers: { kafka: { brokers: [k], encoding: avro } }`,
		"offset":     `receivers: { kafka: { brokers: [k], initial_offset: middle } }`,
		"sasl":       `receivers: { kafka: { brokers: [k], sasl: { mechanism: GSSAPI } } }`,
		"bad regex":  `receivers: { kafka: { brokers: [k], topics: { traces: "^(" } } }`,
		"dest all":   `destinations: [{ name: x, type: kafka, kafka: { brokers: [k], topics: { all: a } } }]`,
		"dest regex": `destinations: [{ name: x, type: kafka, kafka: { brokers: [k], topics: { logs: "^l.*" } } }]`,
	} {
		if _, err := parse([]byte(body)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestLimitsValidate(t *testing.T) {
	c := Default()
	c.Limits = Limits{MaxRequestSize: 4 << 20, MaxAttributes: 128}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	c.Limits.MaxMetricLabels = -1
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "limits.max_metric_labels") {
		t.Errorf("want a max_metric_labels error, got %v", err)
	}
	c.Limits = Limits{MaxMetricSeries: MaxMetricSeries, MaxAttributeValues: MaxAttributeValues}
	if err := c.Validate(); err != nil {
		t.Errorf("the largest cardinality limits: %v", err)
	}
	for want, l := range map[string]Limits{
		"limits.max_metric_series must be 10000 or less":   {MaxMetricSeries: MaxMetricSeries + 1},
		"limits.max_attribute_values must be 1000 or less": {MaxAttributeValues: MaxAttributeValues + 1},
	} {
		c.Limits = l
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}

func TestClockSkewValidate(t *testing.T) {
	c := Default()
	if err := c.Validate(); err != nil || c.ClockSkew != DefaultClockSkew() {
		t.Fatalf("defaults %+v %v", c.ClockSkew, err)
	}
	c.ClockSkew.FutureTolerance = -1
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "clock_skew") {
		t.Errorf("want a clock_skew error, got %v", err)
	}
}

func TestDuplicatesValidate(t *testing.T) {
	c := Default()
	if err := c.Validate(); err != nil || c.Duplicates != DefaultDuplicates() {
		t.Fatalf("defaults %+v %v", c.Duplicates, err)
	}
	c.Duplicates.MaxItems = -1
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "duplicates") {
		t.Errorf("want a duplicates error, got %v", err)
	}
}

func TestArrow(t *testing.T) {
	d := Destination{Name: "a", Type: TypeArrow, Endpoint: "collector:4317", Compression: "zstd"}
	if err := d.Normalize(); err != nil || d.Protocol != TypeArrow || len(d.Signals) != 3 {
		t.Fatalf("%v %+v", err, d)
	}
	bad := []Destination{
		{Name: "a", Type: TypeArrow},
		{Name: "a", Type: TypeArrow, Endpoint: "c:4317", Compression: "lz4"},
		{Name: "a", Type: TypeArrow, Endpoint: "c:4317", Signals: []model.Signal{model.Profiles}},
		{Name: "a", Type: TypeArrow, Endpoint: "c:4317", LoadBalance: &LoadBalance{Endpoints: []string{"x:1"}}},
	}
	for _, b := range bad {
		if err := b.Normalize(); err == nil {
			t.Errorf("no error for %+v", b)
		}
	}
	c, err := parse([]byte("receivers:\n  arrow: {listen: 127.0.0.1:4319}\n"))
	if err != nil || c.Receivers.Arrow.Listen != "127.0.0.1:4319" || c.Receivers.Arrow.MaxRequestSize != 16<<20 {
		t.Errorf("receiver: %v %+v", err, c.Receivers.Arrow)
	}
}

func TestArrowMaxStreams(t *testing.T) {
	c := Default()
	if err := c.Validate(); err != nil || c.Receivers.Arrow.MaxStreams != 32 {
		t.Errorf("default: %d %v", c.Receivers.Arrow.MaxStreams, err)
	}
	c.Receivers.Arrow.MaxStreams = -1
	if err := c.Validate(); err != nil || c.Receivers.Arrow.MaxStreams != -1 {
		t.Errorf("no limit: %d %v", c.Receivers.Arrow.MaxStreams, err)
	}
}

func TestRedactedHidesReceiverTokens(t *testing.T) {
	c := Default()
	c.Receivers.HTTP.Tokens = []string{"t1", "t2"}
	r := c.Redacted()
	if len(r.Receivers.HTTP.Tokens) != 2 || r.Receivers.HTTP.Tokens[0] != redactedValue || c.Receivers.HTTP.Tokens[0] != "t1" {
		t.Errorf("tokens: %v (source %v)", r.Receivers.HTTP.Tokens, c.Receivers.HTTP.Tokens)
	}
}

func TestEndpointWithoutQuery(t *testing.T) {
	for _, ep := range []string{"https://ingest.example.com/v1/traces?api_key=x", "https://ingest.example.com/#k"} {
		d := Destination{Name: "q", Endpoint: ep}
		if err := d.Normalize(); err == nil {
			t.Errorf("%s: no error", ep)
		}
	}
	d := Destination{Name: "lb", LoadBalance: &LoadBalance{Endpoints: []string{"http://a:4318?k=1"}}}
	if err := d.Normalize(); err == nil {
		t.Error("load-balancing endpoint with a query: no error")
	}
}

package pii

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
	"github.com/eenchev/otel-swissknife/internal/transform"
)

func scan(s *Scanner, msg proto.Message) {
	ss := s.Begin()
	model.Walk(msg, ss.Item)
	ss.Done()
}

func find(r Report, kind, key string) *Finding {
	for i := range r.Findings {
		if r.Findings[i].Kind == kind && r.Findings[i].Key == key {
			return &r.Findings[i]
		}
	}
	return nil
}

func sample() proto.Message {
	return testutil.Traces("shop", testutil.Span(1, 1, 0, "POST /pay", tracepb.Span_SPAN_KIND_SERVER, 1, false,
		testutil.Str("user.email", "Jane.Doe@example.com"),
		testutil.Str("card", "4111 1111 1111 1111"),
		testutil.Str("not.card", "4111 1111 1111 1112"),
		testutil.Str("ssn", "id 123-45-6789"),
		testutil.Str("iban", "GB82WEST12345698765432"),
		testutil.Str("jwt", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.sig"),
		testutil.Str("http.request.header.x", "Bearer abcdefghijklmnop1234"),
		testutil.Str("gh", "token ghp_"+strings.Repeat("a", 36)),
		testutil.Str("client.address", "10.1.2.3"),
		testutil.Str("db.password", "hunter2"),
		testutil.Str("api_key", "***"),
		testutil.Str("gen_ai.usage.input_tokens", "12"),
		testutil.Int("http.response.status_code", 200),
		testutil.Str("short", "a@b"),
	))
}

func TestScanner(t *testing.T) {
	s := New()
	scan(s, sample())
	scan(s, sample())
	r := s.Report("")
	cases := []struct{ kind, key, level string }{
		{Email, "user.email", Medium},
		{CreditCard, "card", High},
		{SSN, "ssn", High},
		{IBAN, "iban", High},
		{JWT, "jwt", High},
		{Bearer, "http.request.header.x", High},
		{APIKey, "gh", High},
		{IPAddress, "client.address", Low},
		{SecretKey, "db.password", High},
	}
	for _, tc := range cases {
		f := find(r, tc.kind, tc.key)
		if f == nil || f.Count != 2 || f.Level != tc.level || f.Services[0] != "shop" || f.Where != WhereSpan {
			t.Errorf("%s %s: %+v", tc.kind, tc.key, f)
		}
	}
	if len(r.Findings) != len(cases) {
		t.Errorf("findings %+v", r.Findings)
	}
	if f := find(r, Email, "user.email"); f.Example != "J************m" {
		t.Errorf("mask %q", f.Example)
	}
	if r.Scanned != 2 || s.Totals(model.Traces)[Email] != 2 {
		t.Errorf("scanned %d totals %v", r.Scanned, s.Totals(model.Traces))
	}
	s.Reset("")
	if len(s.Report("").Findings) != 0 || s.Totals(model.Traces)[Email] != 2 {
		t.Error("reset")
	}
}

func TestLogsAndMetrics(t *testing.T) {
	s := New()
	logs := testutil.Logs("app", logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "login by bob@example.org ok")
	logs.ResourceLogs[0].Resource.Attributes = append(logs.ResourceLogs[0].Resource.Attributes,
		testutil.Str("host.ip", "192.168.0.1"))
	logs.ResourceLogs[0].ScopeLogs[0].LogRecords[0].Attributes = []*commonpb.KeyValue{testutil.Str("auth_token", "x1")}
	scan(s, logs)
	r := s.Report("")
	if f := find(r, Email, ""); f == nil || f.Where != WhereLogBody {
		t.Errorf("body: %+v", f)
	}
	if f := find(r, IPAddress, "host.ip"); f == nil || f.Where != WhereResource {
		t.Errorf("resource: %+v", f)
	}
	if f := find(r, SecretKey, "auth_token"); f == nil || f.Where != WhereLog || f.Example != "**" {
		t.Errorf("log attr: %+v", f)
	}
	m := testutil.Gauge("svc", "x", 1)
	dp := m.ResourceMetrics[0].ScopeMetrics[0].Metrics[0].GetGauge().DataPoints[0]
	dp.Attributes = append(dp.Attributes, testutil.Str("user", "carol@example.net"))
	ms := New()
	scan(ms, m)
	if f := find(ms.Report(""), Email, "user"); f == nil || f.Where != WhereDataPoint {
		t.Errorf("data point: %+v", ms.Report(""))
	}
}

func TestMaxFindings(t *testing.T) {
	s := New()
	kvs := make([]*commonpb.KeyValue, 0, maxFindings+2)
	for i := range maxFindings + 2 {
		kvs = append(kvs, testutil.Str("k"+strings.Repeat("x", i%7)+string(rune('a'+i%26))+string(rune(i)), "a@example.com"))
	}
	scan(s, testutil.Traces("s", testutil.Span(1, 1, 0, "x", tracepb.Span_SPAN_KIND_SERVER, 1, false, kvs...)))
	if r := s.Report(""); len(r.Findings) != maxFindings || r.Overflow != 2 {
		t.Errorf("%d findings, overflow %d", len(r.Findings), r.Overflow)
	}
}

func TestHelpers(t *testing.T) {
	if !luhn("4111111111111111") || luhn("4111111111111112") || luhn("123") {
		t.Error("luhn")
	}
	if !ibanOK("GB82WEST12345698765432") || ibanOK("GB00WEST12345698765432") || ibanOK("GB82WEST1234569876543!") {
		t.Error("iban")
	}
	for k, want := range map[string]bool{
		"db.password": true, "API-Key": true, "private_key": true, "set-cookie": true,
		"input_tokens": false, "keyboard": false, "api": false,
	} {
		if secretKey(k) != want {
			t.Errorf("secretKey(%q) != %v", k, want)
		}
	}
	if !redacted("<REDACTED>") || !redacted("****") || redacted("hunter2") {
		t.Error("redacted")
	}
	if mask("abcd") != "****" {
		t.Error("mask")
	}
	long := "x " + strings.Repeat("y", maxScanLen) + " a@example.com"
	s := New()
	scan(s, testutil.Traces("s", testutil.Span(1, 1, 0, "x", tracepb.Span_SPAN_KIND_SERVER, 1, false, testutil.Str("k", long))))
	if len(s.Report("").Findings) != 0 {
		t.Error("only the first bytes are scanned")
	}
}

// Each redact step compiles, and removes the value from the data.
func TestRedactSteps(t *testing.T) {
	msg := sample()
	s := New()
	scan(s, msg)
	found := s.Report("").Findings
	steps := make([]string, 0, len(found))
	for _, f := range found {
		st, err := Step(Target{Signal: model.Traces, Where: f.Where, Key: f.Key, Kind: f.Kind})
		if err != nil {
			t.Fatal(err)
		}
		ch, err := transform.Compile([]config.Processor{st})
		if err != nil {
			t.Fatalf("%s: %v", st.Statements[0], err)
		}
		out, _, err := ch.Apply(model.Traces, msg, nil)
		if err != nil {
			t.Fatal(err)
		}
		msg = out
		steps = append(steps, st.Name)
	}
	again := New()
	scan(again, msg)
	if r := again.Report(""); len(r.Findings) != 0 {
		t.Errorf("left after %v: %+v", steps, r.Findings)
	}
	logs := testutil.Logs("app", logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "mail bob@example.org now")
	st, _ := Step(Target{Signal: model.Logs, Where: WhereLogBody, Kind: Email})
	ch, err := transform.Compile([]config.Processor{st})
	if err != nil {
		t.Fatal(err)
	}
	out, _, _ := ch.Apply(model.Logs, logs, nil)
	model.Walk(out, func(v *model.View) {
		if v.Name != "mail *** now" {
			t.Errorf("body %q", v.Name)
		}
	})
	for _, bad := range []Target{
		{Signal: model.Traces, Where: WhereSpan, Key: "k", Kind: "nope"},
		{Signal: model.Traces, Where: WhereSpan, Kind: Email},
		{Signal: model.Traces, Where: WhereLog, Key: "k", Kind: Email},
	} {
		if _, err := Step(bad); err == nil {
			t.Errorf("%+v: no error", bad)
		}
	}
	if !HasStep([]config.Processor{{Name: "Redact email in span k"}}, "redact email in span k") {
		t.Error("HasStep")
	}
}

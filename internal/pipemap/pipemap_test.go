package pipemap

import (
	"slices"
	"testing"
	"time"

	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

var base = time.Unix(1_700_000_000, 0)

func feed(m *Map, r Request, msg proto.Message) {
	s := m.Begin(r)
	model.Walk(msg, s.Item)
	s.Done()
}

func spans(svc string, n int) proto.Message {
	sp := make([]*tracepb.Span, 0, n)
	for i := range n {
		sp = append(sp, testutil.Span(1, byte(i+1), 0, "GET /", tracepb.Span_SPAN_KIND_SERVER, 1, false))
	}
	req := testutil.Traces(svc, sp...)
	req.ResourceSpans[0].Resource.Attributes = append(req.ResourceSpans[0].Resource.Attributes,
		testutil.Str("service.namespace", "shop"), testutil.Str("telemetry.sdk.language", "go"))
	return req
}

func TestMap(t *testing.T) {
	m := New()
	col := Request{
		Signal: model.Traces, Transport: "grpc", Peer: "10.0.0.5:4317", Received: base,
		UserAgent: "OpenTelemetry Collector Contrib/0.110.0 (linux/amd64)",
	}
	feed(m, col, spans("checkout", 3))
	col.Received = base.Add(time.Second)
	feed(m, col, spans("checkout", 2))
	direct := Request{
		Signal: model.Traces, Transport: "http/protobuf", Peer: "[::1]:5555", Received: base,
		UserAgent: "OTel-OTLP-Exporter-Go/1.28.0",
	}
	feed(m, direct, spans("checkout", 1))
	logs := Request{Signal: model.Logs, Transport: "kafka", Peer: "broker", Received: base}
	feed(m, logs, testutil.Logs("web", logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "a", "b"))
	feed(m, logs, testutil.Traces("empty")) // no items

	own := logs
	own.NotForwarded = true
	feed(m, own, testutil.Logs("web", logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "a"))
	r := m.Report("", base.Add(30*time.Second))
	if len(r.Flows) != 4 || !slices.ContainsFunc(r.Flows, func(f Flow) bool { return f.NotForwarded && f.Items == 1 }) {
		t.Fatalf("own telemetry: %+v", r.Flows)
	}
	r.Flows = slices.DeleteFunc(r.Flows, func(f Flow) bool { return f.NotForwarded })
	if len(r.Flows) != 3 {
		t.Fatalf("flows %+v", r.Flows)
	}
	f := r.Flows[0]
	if f.Service != "checkout" || f.Items != 5 || f.Requests != 2 || f.Agent != "OpenTelemetry Collector Contrib/0.110.0" ||
		f.Peer != "10.0.0.5" || f.Namespace != "shop" || f.SDK != "go" || !f.Active ||
		!f.FirstSeen.Equal(base) || !f.LastSeen.Equal(base.Add(time.Second)) {
		t.Errorf("collector flow %+v", f)
	}
	if f := r.Flows[2]; f.Peer != "::1" || f.Agent != "OTel-OTLP-Exporter-Go/1.28.0" || f.Transport != "http/protobuf" {
		t.Errorf("direct flow %+v", f)
	}
	if f := r.Flows[1]; f.Signal != model.Logs || f.Peer != "broker" || f.Agent != "" || f.Items != 2 {
		t.Errorf("logs flow %+v", f)
	}
	if got := len(m.Report(model.Logs, base).Flows); got != 2 {
		t.Errorf("logs only: %d", got)
	}
	flows := m.Report("", base).Flows
	if Services(flows, model.Traces, base) != 1 || Services(flows, model.Traces, base.Add(2*time.Minute)) != 0 {
		t.Error("services")
	}
	if m.Report("", base.Add(2*time.Minute)).Flows[0].Active {
		t.Error("stale flow is active")
	}
	m.Reset("")
	if len(m.Report("", base).Flows) != 0 {
		t.Error("reset")
	}
}

func TestOverflow(t *testing.T) {
	m := New()
	for i := range maxFlows + 1 {
		feed(m, Request{Signal: model.Traces, Transport: "grpc", Peer: string(rune('a' + i%26)), Received: base},
			testutil.Traces("s"+string(rune(i)), testutil.Span(1, 1, 0, "x", tracepb.Span_SPAN_KIND_SERVER, 1, false)))
	}
	if r := m.Report("", base); len(r.Flows) != maxFlows || r.Overflow != 1 {
		t.Errorf("overflow %d %d", len(r.Flows), r.Overflow)
	}
}

func TestRate(t *testing.T) {
	m := New()
	r := Request{Signal: model.Traces, Transport: "grpc", Received: base}
	feed(m, r, spans("a", 30))
	at := func(d time.Duration) float64 { return m.Report("", base.Add(d)).Flows[0].Rate }
	if got, want := at(0), 30.0/50; got != want { // base is 20 s into a bucket
		t.Errorf("rate %v, want %v", got, want)
	}
	r.Received = base.Add(30 * time.Second)
	feed(m, r, spans("a", 15))
	if got, want := at(30*time.Second), 45.0/50; got != want {
		t.Errorf("rate %v, want %v", got, want)
	}
	if got, want := at(60*time.Second), 15.0/50; got != want {
		t.Errorf("rate a bucket later %v, want %v", got, want)
	}
	if got := at(5 * time.Minute); got != 0 {
		t.Errorf("old rate %v", got)
	}
	r.Received = base.Add(5 * time.Minute)
	feed(m, r, spans("a", 5))
	if got, want := at(5*time.Minute), 5.0/50; got != want {
		t.Errorf("rate after a gap %v, want %v", got, want)
	}
}

func TestAgent(t *testing.T) {
	for in, want := range map[string]string{
		"":                              "",
		"curl":                          "curl",
		"grpc-go/1.60.0":                "grpc-go/1.60.0",
		"OTel-OTLP-Exporter-Java/1.3 x": "OTel-OTLP-Exporter-Java/1.3",
	} {
		if got := agent(in); got != want {
			t.Errorf("agent(%q) = %q, want %q", in, got, want)
		}
	}
}

// A request that comes a little late keeps the counts of the newer ones.
func TestRateOutOfOrder(t *testing.T) {
	var f Flow
	t0 := time.Unix(3000, 0)
	f.add(10, t0.Add(-time.Second))
	f.add(20, t0)
	f.add(5, t0.Add(-time.Second))
	if f.cur != 20 || f.prev != 15 {
		t.Errorf("cur %d, prev %d", f.cur, f.prev)
	}
}

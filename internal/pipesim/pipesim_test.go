package pipesim

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

var t0 = time.Unix(1_700_000_000, 0)

// inputs: 4 traces of 2 spans (trace 4 has a /health root), one span of
// each trace per request, and one logs request of 3 records.
func inputs() []Input {
	var in []Input
	for i := byte(1); i <= 4; i++ {
		path := "/api"
		if i == 4 {
			path = "/health"
		}
		at := t0.Add(time.Duration(i) * 100 * time.Millisecond)
		root := testutil.Span(i, i*10, 0, "GET", tracepb.Span_SPAN_KIND_SERVER, 50, i == 2, testutil.Str("url.path", path))
		child := testutil.Span(i, i*10+1, i*10, "SELECT", tracepb.Span_SPAN_KIND_CLIENT, 5, false)
		in = append(in,
			Input{Signal: model.Traces, Received: at, Msg: testutil.Traces("shop", root)},
			Input{Signal: model.Traces, Received: at.Add(time.Millisecond), Msg: testutil.Traces("db", child)})
	}
	in = append(in, Input{Signal: model.Logs, Received: t0, Msg: testutil.Logs("shop", logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "a", "b", "c")})
	return in
}

func grpcDest(name string, signals ...model.Signal) config.Destination {
	return config.Destination{Name: name, Endpoint: "localhost:4317", Protocol: "grpc", Signals: signals}
}

func reasonItems(rs []Reason, prefix string) int {
	n := 0
	for _, r := range rs {
		if strings.HasPrefix(r.Reason, prefix) {
			n += r.Items
		}
	}
	return n
}

func TestRunNoPipeline(t *testing.T) {
	rep, err := Run(Pipeline{}, inputs())
	if err != nil {
		t.Fatal(err)
	}
	in := rep.Stages[0].Out
	if in.Requests != 9 || in.Items != 11 || in.Traces != 4 {
		t.Errorf("input = %+v", in)
	}
	for _, st := range rep.Stages[1:3] {
		if st.Out != in {
			t.Errorf("stage %s changed the data: %+v", st.Name, st.Out)
		}
	}
	if len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], "implicit black hole") {
		t.Errorf("notes = %v", rep.Notes)
	}
	if got := reasonItems(rep.Stages[3].Reasons, "no enabled destination"); got != 11 {
		t.Errorf("unrouted = %d", got)
	}
}

func TestRunTransformsFilters(t *testing.T) {
	p := Pipeline{Processors: []config.Processor{
		{Name: "drop-health", Type: "filter", Signal: "traces", Conditions: []string{`span.attributes["url.path"] == "/health"`}},
		{Name: "tag", Type: "transform", Signal: "logs", Statements: []string{`set(log.attributes["env"], "dev")`}},
		{Name: "off", Type: "filter", Signal: "logs", Conditions: []string{"true"}, Disabled: true},
	}, Destinations: []config.Destination{grpcDest("main", model.Traces, model.Logs)}}
	rep, err := Run(p, inputs())
	if err != nil {
		t.Fatal(err)
	}
	tr := rep.Stages[1]
	if tr.Out.Items != 10 || tr.Out.Requests != 8 {
		t.Errorf("transforms out = %+v", tr.Out)
	}
	if reasonItems(tr.Reasons, `filter "drop-health" removed`) != 1 || reasonItems(tr.Reasons, `transform "tag" changed`) != 3 {
		t.Errorf("reasons = %+v", tr.Reasons)
	}
}

func TestRunBadProcessor(t *testing.T) {
	_, err := Run(Pipeline{Processors: []config.Processor{{Name: "x", Type: "filter", Signal: "traces", Conditions: []string{"nope("}}}}, inputs())
	if err == nil {
		t.Fatal("no error for a bad condition")
	}
}

func TestRunSampling(t *testing.T) {
	p := Pipeline{Sampling: config.Sampling{Tail: &config.TailSampling{Policies: []map[string]any{
		{"name": "errors", "type": "status_code", "status_code": map[string]any{"status_codes": []any{"ERROR"}}},
	}}}, Destinations: []config.Destination{grpcDest("main")}}
	rep, err := Run(p, inputs())
	if err != nil {
		t.Fatal(err)
	}
	st := rep.Stages[2]
	if st.Out.Traces != 1 || st.Out.Items != 2+3 {
		t.Errorf("sampling out = %+v", st.Out)
	}
	if reasonItems(st.Reasons, `tail policy "errors" kept`) != 2 || reasonItems(st.Reasons, "no tail policy") != 6 {
		t.Errorf("reasons = %+v", st.Reasons)
	}
	head := Pipeline{Sampling: config.Sampling{Head: &config.HeadSampling{SamplingPercentage: 0.0001}}}
	rep, err = Run(head, inputs())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stages[2].Out.Traces != 0 || reasonItems(rep.Stages[2].Reasons, "head sampling") != 8 {
		t.Errorf("head: %+v", rep.Stages[2])
	}
}

func TestRunRoutingAndBalancing(t *testing.T) {
	lb := grpcDest("lb", model.Traces)
	lb.Endpoint = ""
	lb.LoadBalance = &config.LoadBalance{Endpoints: []string{"b:4317", "a:4317"}, Routing: "trace_id"}
	dns := grpcDest("dns", model.Traces)
	dns.Endpoint = ""
	dns.LoadBalance = &config.LoadBalance{DNS: "collector:4317"}
	off := grpcDest("off")
	off.Disabled = true
	p := Pipeline{Destinations: []config.Destination{
		grpcDest("main", model.Logs), lb, dns, off, {Name: "hole", Type: "blackhole"},
	}}
	rep, err := Run(p, inputs())
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Destination{}
	for _, d := range rep.Destinations {
		byName[d.Name] = d
	}
	if byName["main"].Routed.Items != 3 || reasonItems(byName["main"].Reasons, "does not take traces") != 8 {
		t.Errorf("main = %+v", byName["main"])
	}
	bs := byName["lb"].Backends
	if len(bs) != 2 || bs[0].Endpoint != "a:4317" || bs[0].Items+bs[1].Items != 8 || bs[0].Traces+bs[1].Traces != 4 {
		t.Errorf("backends = %+v", bs)
	}
	if !byName["off"].Disabled || byName["off"].Routed.Items != 0 || byName["hole"].Routed.Items != 11 {
		t.Errorf("off/hole = %+v %+v", byName["off"], byName["hole"])
	}
	notes := strings.Join(rep.Notes, "\n")
	if !strings.Contains(notes, "DNS") || !strings.Contains(notes, "black hole") {
		t.Errorf("notes = %v", rep.Notes)
	}
}

func TestRunRoundRobin(t *testing.T) {
	lb := grpcDest("lb", model.Traces)
	lb.Endpoint = ""
	lb.LoadBalance = &config.LoadBalance{Endpoints: []string{"a:1", "b:1"}, Routing: "round_robin"}
	rep, err := Run(Pipeline{Destinations: []config.Destination{lb}}, inputs())
	if err != nil {
		t.Fatal(err)
	}
	if bs := rep.Destinations[0].Backends; bs[0].Items != 4 || bs[1].Items != 4 {
		t.Errorf("round robin = %+v", bs)
	}
}

func TestRunBatchingAndLimits(t *testing.T) {
	d := grpcDest("main", model.Traces, model.Logs)
	d.Batch = &config.Batch{Enabled: true, MaxItems: 3, Timeout: config.Duration(250 * time.Millisecond)}
	p := Pipeline{Destinations: []config.Destination{d}, Limits: config.Limits{MaxAttributes: 0, MaxAttributeValueLength: 4}}
	rep, err := Run(p, inputs())
	if err != nil {
		t.Fatal(err)
	}
	got := rep.Destinations[0]
	// traces: 8 spans in 4 pairs 100 ms apart, 3 at most per batch, a
	// batch older than 250 ms closes: [1a 1b 2a] [2b 3a 3b] [4a 4b]; logs: 1.
	if !got.Batching || got.Sent.Requests != 4 || got.Sent.Items != 11 {
		t.Errorf("sent = %+v", got.Sent)
	}
	// url.path values "/api" fit in 4 bytes, "/health" does not.
	if got.OverLimit != 1 || reasonItems(got.Reasons, "backend limit: attribute value too long") != 1 {
		t.Errorf("limits = %d %+v", got.OverLimit, got.Reasons)
	}
	p.Limits = config.Limits{MaxRequestSize: 10}
	rep, _ = Run(p, inputs())
	if rep.Destinations[0].OverLimit != 11 {
		t.Errorf("request size: %+v", rep.Destinations[0])
	}
}

func TestRunBadDestination(t *testing.T) {
	if _, err := Run(Pipeline{Destinations: []config.Destination{{Name: "x"}}}, inputs()); err == nil {
		t.Fatal("no error for a destination without an endpoint")
	}
}

// The same inputs and pipeline give the same report.
func TestRunDeterministic(t *testing.T) {
	lb := grpcDest("lb", model.Traces)
	lb.Endpoint = ""
	lb.LoadBalance = &config.LoadBalance{Endpoints: []string{"a:1", "b:1", "c:1"}}
	p := Pipeline{
		Sampling:     config.Sampling{Head: &config.HeadSampling{SamplingPercentage: 50}},
		Destinations: []config.Destination{lb},
	}
	var first string
	for range 5 {
		rep, err := Run(p, inputs())
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(rep)
		if err != nil {
			t.Fatal(err)
		}
		if first == "" {
			first = string(b)
		} else if string(b) != first {
			t.Fatalf("report changed:\n%s\n%s", first, b)
		}
	}
}

// A DNS load balancer uses the answer in resolve; without one, a note
// tells how to add it.
func TestRunDNSResolve(t *testing.T) {
	dns := grpcDest("dns", model.Traces)
	dns.Endpoint = ""
	dns.LoadBalance = &config.LoadBalance{DNS: "collector:4317"}
	p := Pipeline{Destinations: []config.Destination{dns}}
	rep, err := Run(p, inputs())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Destinations[0].Backends != nil || !strings.Contains(strings.Join(rep.Notes, " "), "under resolve") {
		t.Errorf("no answer: %+v %v", rep.Destinations[0].Backends, rep.Notes)
	}
	p.Resolve = map[string][]string{"collector:4317": {"10.0.0.2:4317", "10.0.0.1:4317"}}
	if rep, err = Run(p, inputs()); err != nil {
		t.Fatal(err)
	}
	bs := rep.Destinations[0].Backends
	if len(bs) != 2 || bs[0].Endpoint != "10.0.0.1:4317" || bs[0].Items+bs[1].Items != 8 ||
		!strings.Contains(strings.Join(rep.Notes, " "), "2 backends of resolve") {
		t.Errorf("resolved: %+v %v", bs, rep.Notes)
	}
}

// The batches of a destination split by its forwarded headers, as in the
// batcher; a redacted header gets a note.
func TestRunBatchingByHeaders(t *testing.T) {
	in := inputs()
	for i := range in {
		tenant := "a"
		if i%2 == 1 {
			tenant = "b"
		}
		in[i].Headers = map[string]string{"x-tenant": tenant, "x-other": "ignored"}
	}
	d := grpcDest("main", model.Traces)
	d.Batch = &config.Batch{Enabled: true, MaxItems: 100, Timeout: config.Duration(time.Minute)}
	p := Pipeline{Destinations: []config.Destination{d}}
	rep, err := Run(p, in)
	if err != nil {
		t.Fatal(err)
	}
	if got := rep.Destinations[0].Sent.Requests; got != 1 {
		t.Errorf("without forward_headers: %d batches, want 1", got)
	}
	p.Destinations[0].ForwardHeaders = []string{"X-Tenant"}
	if rep, err = Run(p, in); err != nil {
		t.Fatal(err)
	}
	if got := rep.Destinations[0].Sent.Requests; got != 2 {
		t.Errorf("by x-tenant: %d batches, want 2", got)
	}
	in[0].Headers["x-tenant"] = "<redacted>"
	if rep, err = Run(p, in); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(rep.Notes, " "), "x-tenant, which the capture keeps redacted") {
		t.Errorf("notes %v", rep.Notes)
	}
}

// The requests keep their headers and live answers after a transform and
// after the sampling: the delivery uses them.
func TestStagesKeepAnswers(t *testing.T) {
	in := inputs()[:8]
	for i := range in {
		in[i].Headers = map[string]string{"tenant": strconv.Itoa(i % 2)}
		in[i].Results = map[string]flow.Result{"a": {State: flow.StateError, Code: "Unavailable", Attempts: 2}}
	}
	d := grpcDest("a", model.Traces)
	d.Batch, d.ForwardHeaders = &config.Batch{Enabled: true, MaxItems: 100, Timeout: config.Duration(time.Minute)}, []string{"tenant"}
	rep, err := Run(Pipeline{
		Processors:   []config.Processor{{Name: "tag", Type: "transform", Signal: "traces", Statements: []string{`set(span.attributes["env"], "dev")`}}},
		Sampling:     config.Sampling{Head: &config.HeadSampling{SamplingPercentage: 100}},
		Destinations: []config.Destination{d},
	}, in)
	if err != nil {
		t.Fatal(err)
	}
	if got := rep.Destinations[0]; got.Delivery.Answers != "capture" || got.Delivery.Failed != 8 || got.Sent.Requests != 2 {
		t.Errorf("%+v", got)
	}
}

package e2e

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/mcpserver"
	"github.com/eenchev/otel-swissknife/internal/pipemap"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

type mapReport struct {
	Flows []struct {
		Service   string `json:"service"`
		Transport string `json:"transport"`
		Peer      string `json:"peer"`
		Agent     string `json:"agent"`
		Items     int    `json:"items"`
		Active    bool   `json:"active"`
	} `json:"flows"`
	Destinations []struct {
		Name    string   `json:"name"`
		Signals []string `json:"signals"`
	} `json:"destinations"`
}

// The map shows the service, the sender and the receiver of a request, and
// the destinations.
func TestPipelineMap(t *testing.T) {
	backend := start(t, "async")
	proxy := start(t, "primary", grpcDest("main", backend.grpcAddr))
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Fatal(err)
	}
	url := proxy.api.URL + "/api/v1/map"
	var rep mapReport
	eventually(t, "the flow", func() bool {
		getJSON(t, url+"?signal=traces", &rep)
		return len(rep.Flows) == 1
	})
	f := rep.Flows[0]
	if f.Transport != "grpc" || f.Peer != "127.0.0.1" || !strings.HasPrefix(f.Agent, "grpc-go/") || f.Items == 0 || !f.Active {
		t.Errorf("flow %+v", f)
	}
	if len(rep.Destinations) != 1 || rep.Destinations[0].Name != "main" {
		t.Errorf("destinations %+v", rep.Destinations)
	}
	if code, _ := sendJSON(t, http.MethodGet, url+"?signal=nope", nil); code != http.StatusBadRequest {
		t.Errorf("bad signal: %d", code)
	}
	if !strings.Contains(get(t, proxy.api.URL+"/metrics"), `otel_swissknife_active_services{signal="traces"} 1`) {
		t.Error("metric")
	}

	hs, _ := mcpServer(t, func(c *mcpserver.Config) { c.Proxy.URL = proxy.api.URL })
	cs := mcpSession(t, hs.URL)
	text, isErr := callText(t, cs, "get_pipeline_map", map[string]any{"signal": "traces"})
	var got mapReport
	if isErr || json.Unmarshal([]byte(text), &got) != nil || len(got.Flows) != 1 {
		t.Errorf("get_pipeline_map: %v %s", isErr, text)
	}
	if _, isErr = callText(t, cs, "reset_pipeline_map", nil); isErr {
		t.Error("reset_pipeline_map")
	}
	getJSON(t, url, &rep)
	if len(rep.Flows) != 0 {
		t.Errorf("after reset %+v", rep.Flows)
	}
}

// The map has the steps of each signal in their order, with the items that
// each step kept and dropped, and the own steps of a destination.
func TestPipelineMapSteps(t *testing.T) {
	proxy := start(t, "primary", config.Destination{
		Name: "main", Type: config.TypeBlackhole, Batch: &config.Batch{Enabled: true},
		Faults: &config.Faults{Latency: config.Duration(time.Millisecond)},
	})
	if err := proxy.p.SetProcessors([]config.Processor{
		{Name: "off", Type: "filter", Signal: "traces", Conditions: []string{"true"}, Disabled: true},
		{Name: "tag", Type: "transform", Signal: "traces", Statements: []string{`set(span.attributes["a"], "b")`}},
		{Name: "drop-errors", Type: "filter", Signal: "traces", Conditions: []string{"span.status.code == 2"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := proxy.p.SetSampling(config.Sampling{
		Head: &config.HeadSampling{SamplingPercentage: 100},
		Tail: &config.TailSampling{DecisionWait: config.Duration(time.Hour), NumTraces: 10, Policies: []map[string]any{
			{"name": "all", "type": "always_sample"},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	spans := testutil.Traces("web",
		testutil.Span(1, 1, 0, "ok", tracepb.Span_SPAN_KIND_SERVER, 1, false),
		testutil.Span(1, 2, 1, "bad", tracepb.Span_SPAN_KIND_CLIENT, 1, true))
	if _, err := exportTraces(t, proxy.grpcAddr, spans); err != nil {
		t.Fatal(err)
	}
	var rep struct {
		Pipelines    []pipemap.Pipeline    `json:"pipelines"`
		Destinations []pipemap.Destination `json:"destinations"`
	}
	getJSON(t, proxy.api.URL+"/api/v1/map?signal=traces", &rep)
	if len(rep.Pipelines) != 1 {
		t.Fatalf("pipelines %+v", rep.Pipelines)
	}
	want := []pipemap.Step{
		{Type: "transform", Name: "tag", Kept: 2},
		{Type: "filter", Name: "drop-errors", Kept: 1, Dropped: 1},
		{Type: "head_sampling", Name: "100%", Kept: 1},
		{Type: "tail_sampling", Waiting: 1},
	}
	got := rep.Pipelines[0].Steps
	for i := range got {
		got[i].LastSeen = time.Time{}
	}
	if !slices.Equal(got, want) {
		t.Errorf("steps %+v, want %+v", got, want)
	}
	if d := rep.Destinations; len(d) != 1 || !slices.Equal(d[0].Steps, []string{"batching", "fault_injection"}) {
		t.Errorf("destinations %+v", d)
	}
}

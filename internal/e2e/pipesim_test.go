package e2e

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipesim"
)

type simAnswer struct {
	Items   int             `json:"items"`
	Current *pipesim.Report `json:"current"`
	Draft   *pipesim.Report `json:"draft"`
}

func postSim(t *testing.T, n *node, body map[string]string) (code int, ans simAnswer, raw string) {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.Post(n.api.URL+"/api/v1/pipeline/simulate", "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(res.Body)
	_ = json.Unmarshal(buf.Bytes(), &ans)
	return res.StatusCode, ans, buf.String()
}

// The simulation replays the live tails through the live and a draft
// pipeline, and sends nothing to the destination.
func TestPipelineSimulation(t *testing.T) {
	b := newFakeBackend(t, nil)
	dest := backendDest(b, tGRPC, "", false)
	dest.Headers = map[string]string{"authorization": "Bearer secret"}
	n := start(t, "primary", dest)
	expectOK(t, b, model.Traces, sendOTLP(t, n, tGRPC, model.Traces, sample(model.Traces), ""))
	expectOK(t, b, model.Logs, sendOTLP(t, n, tGRPC, model.Logs, sample(model.Logs), ""))
	eventually(t, "the tails to hold the items", func() bool {
		_, a, _ := postSim(t, n, map[string]string{})
		return a.Items == 6
	})

	var tmpl struct{ Draft string }
	getJSON(t, n.api.URL+"/api/v1/pipeline/simulate/draft", &tmpl)
	if !strings.Contains(tmpl.Draft, "name: backend") || strings.Contains(tmpl.Draft, "secret") ||
		!strings.Contains(tmpl.Draft, "max_elapsed_time:") || !strings.Contains(tmpl.Draft, "workers:") {
		t.Fatalf("draft template:\n%s", tmpl.Draft)
	}

	draft := `processors:
  - name: drop-b
    type: filter
    signal: traces
    conditions: ['span.name == "b"']
destinations:
  - {name: backend, endpoint: x:4317, signals: [traces]}
`
	code, a, raw := postSim(t, n, map[string]string{"draft": draft})
	if code != http.StatusOK {
		t.Fatalf("status %d: %s", code, raw)
	}
	if got := a.Current.Stages[3].Out.Items; got != 6 {
		t.Errorf("current routed %d items, want 6", got)
	}
	if got := a.Draft.Stages[1].Out.Items; got != 5 {
		t.Errorf("draft after the filter: %d items, want 5", got)
	}
	if d := a.Draft.Destinations[0]; d.Routed.Items != 2 || len(d.Reasons) != 1 {
		t.Errorf("draft destination: %+v", d)
	}
	// The live destination answered OK: the replay uses its answers.
	if d := a.Current.Destinations[0].Delivery; d.Answers != "capture" || d.Attempts != 2 || d.Failed != 0 {
		t.Errorf("current delivery: %+v", d)
	}
	time.Sleep(100 * time.Millisecond)
	if at, _ := b.counts(model.Traces); at != 1 {
		t.Errorf("the simulation sent data: %d attempts at the backend", at)
	}
	for _, bad := range []string{"nope: 1", "processors: [{type: filter, signal: traces, conditions: ['bad(']}]", ":"} {
		if code, _, _ := postSim(t, n, map[string]string{"draft": bad}); code != http.StatusBadRequest {
			t.Errorf("draft %q: status %d, want 400", bad, code)
		}
	}
	if code, _, _ := postSim(t, n, map[string]string{"capture": "nope"}); code != http.StatusNotFound {
		t.Errorf("unknown capture: status %d", code)
	}
}

// The simulation uses the backends that a live DNS load balancer has
// resolved, and the draft template shows them and the forwarded headers.
func TestPipelineSimulationDNS(t *testing.T) {
	b := newFakeBackend(t, nil)
	_, port, err := net.SplitHostPort(b.grpcAddr)
	if err != nil {
		t.Fatal(err)
	}
	dest := backendDest(b, tGRPC, "", false)
	dest.Endpoint, dest.ForwardHeaders = "", []string{"X-Tenant"}
	dest.LoadBalance = &config.LoadBalance{DNS: "localhost:" + port}
	n := start(t, "primary", dest)
	// localhost can also resolve to ::1, where the backend does not
	// listen: the answer does not matter, only the capture and the DNS.
	_ = sendOTLP(t, n, tGRPC, model.Traces, sample(model.Traces), "")
	var tmpl struct{ Draft string }
	eventually(t, "the tail and the DNS answer", func() bool {
		getJSON(t, n.api.URL+"/api/v1/pipeline/simulate/draft", &tmpl)
		return strings.Contains(tmpl.Draft, "resolve:")
	})
	if !strings.Contains(tmpl.Draft, "x-tenant") && !strings.Contains(tmpl.Draft, "X-Tenant") {
		t.Errorf("draft template has no forward_headers:\n%s", tmpl.Draft)
	}
	code, a, raw := postSim(t, n, map[string]string{"capture": "tail-traces"})
	if code != http.StatusOK || len(a.Current.Destinations) != 1 || len(a.Current.Destinations[0].Backends) == 0 {
		t.Fatalf("status %d: %s", code, raw)
	}
	// A draft answer replaces the live one.
	draft := "resolve:\n  localhost:" + port + ": [10.0.0.1:4317, 10.0.0.2:4317, 10.0.0.3:4317]\n"
	if _, a, raw = postSim(t, n, map[string]string{"capture": "tail-traces", "draft": draft}); len(a.Draft.Destinations[0].Backends) != 3 ||
		len(a.Current.Destinations[0].Backends) == 3 {
		t.Errorf("draft resolve: %s", raw)
	}
}

package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/mcpserver"
	"github.com/eenchev/otel-swissknife/internal/sampling"
)

const errorPolicy = "policies:\n  - {name: errors, type: status_code, status_code: {status_codes: [ERROR]}}\n"

// The simulator runs policies on the spans of the traces live tail, from
// the API and from the MCP server.
func TestTailSamplingSimulate(t *testing.T) {
	proxy := start(t, "async")
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Fatal(err)
	}
	url := proxy.api.URL + "/api/v1/sampling/simulate"
	var rep sampling.Report
	eventually(t, "the simulated trace", func() bool {
		code, out := postJSON(t, url, map[string]any{"policies": errorPolicy})
		return code == http.StatusOK && json.Unmarshal(out, &rep) == nil && rep.Spans == 2
	})
	if rep.Traces != 1 || rep.SampledTraces != 1 || rep.Items[0].Root != "GET /pay" {
		t.Errorf("report %+v", rep)
	}
	if code, out := postJSON(t, url, map[string]any{"policies": "- {name: a, type: nope}"}); code != http.StatusBadRequest {
		t.Errorf("bad policy: %d %s", code, out)
	}
	if code, _ := postJSON(t, url, map[string]any{"policies": errorPolicy, "capture": "nope"}); code != http.StatusNotFound {
		t.Errorf("unknown capture: %d", code)
	}

	hs, _ := mcpServer(t, func(c *mcpserver.Config) { c.Proxy.URL = proxy.api.URL; c.ReadOnly = true })
	cs := mcpSession(t, hs.URL)
	out, isErr := callText(t, cs, "simulate_tail_sampling", map[string]any{"policies": errorPolicy, "only": "sampled"})
	if isErr || !strings.Contains(out, `"sampled_traces":1`) {
		t.Errorf("simulate_tail_sampling: %v %s", isErr, out)
	}
}

package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/mcpserver"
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

package e2e

import (
	"net/http"
	"strings"
	"testing"
)

// The Collector config follows the live settings: a destination with a
// header and the head sampling set from the API.
func TestCollectorConfigAPI(t *testing.T) {
	d := grpcDest("main", "backend:4317")
	d.Headers = map[string]string{"authorization": "Bearer top-secret"}
	proxy := start(t, "primary", d)
	base := proxy.api.URL + "/api/v1"
	if code, out := putJSON(t, base+"/sampling", map[string]any{"head": map[string]any{"sampling_percentage": 10}}); code != http.StatusOK {
		t.Fatalf("head: %d %s", code, out)
	}
	var out struct {
		YAML        string
		Notes       []string
		Diagnostics []struct{ Severity, Message string }
	}
	getJSON(t, base+"/collector-config", &out)
	for _, want := range []string{"otlp/main:", "endpoint: backend:4317", "probabilistic_sampler", "${env:MAIN_AUTHORIZATION}"} {
		if !strings.Contains(out.YAML, want) {
			t.Errorf("no %q in\n%s", want, out.YAML)
		}
	}
	if strings.Contains(out.YAML, "top-secret") {
		t.Errorf("the config has the secret:\n%s", out.YAML)
	}
	for _, d := range out.Diagnostics {
		if d.Severity == "error" {
			t.Errorf("lint: %s", d.Message)
		}
	}
	if len(out.Notes) == 0 {
		t.Error("no notes")
	}
}

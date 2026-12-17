package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/duplicates"
	"github.com/eenchev/otel-swissknife/internal/mcpserver"
)

// A retry sends the same spans again: the detector counts them.
func TestDuplicates(t *testing.T) {
	proxy := start(t, "primary")
	for range 2 {
		if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
			t.Fatal(err)
		}
	}
	url := proxy.api.URL + "/api/v1/duplicates"
	var rep duplicates.Report
	eventually(t, "the duplicates", func() bool {
		getJSON(t, url+"?signal=traces", &rep)
		return len(rep.Sources) == 1 && rep.Sources[0].Duplicates > 0
	})
	s := rep.Sources[0]
	if s.Items != 2*s.Duplicates || s.SameRequest != 0 {
		t.Errorf("source %+v", s)
	}
	if code, _ := sendJSON(t, http.MethodGet, url+"?signal=nope", nil); code != http.StatusBadRequest {
		t.Errorf("bad signal: %d", code)
	}
	if code, _ := putJSON(t, url+"/settings", map[string]any{"max_items": -1}); code != http.StatusBadRequest {
		t.Errorf("negative max_items: %d", code)
	}
	if code, out := putJSON(t, url+"/settings", map[string]any{"window": "5m"}); code != http.StatusOK ||
		!strings.Contains(string(out), `"window":"5m0s"`) {
		t.Errorf("settings: %d %s", code, out)
	}
	line := `otel_swissknife_duplicate_items_total{signal="traces"} `
	if m := get(t, proxy.api.URL+"/metrics"); !strings.Contains(m, line) || strings.Contains(m, line+"0\n") {
		t.Error("metric")
	}

	hs, _ := mcpServer(t, func(c *mcpserver.Config) { c.Proxy.URL = proxy.api.URL })
	cs := mcpSession(t, hs.URL)
	text, isErr := callText(t, cs, "get_duplicates", map[string]any{"signal": "traces"})
	var got duplicates.Report
	if isErr || json.Unmarshal([]byte(text), &got) != nil || len(got.Sources) != 1 {
		t.Errorf("get_duplicates: %v %s", isErr, text)
	}
	if _, isErr = callText(t, cs, "set_duplicate_settings", map[string]any{"body": map[string]any{"window": "2m"}}); isErr {
		t.Error("set_duplicate_settings")
	}
	if _, isErr = callText(t, cs, "reset_duplicates", nil); isErr {
		t.Error("reset_duplicates")
	}
	getJSON(t, url, &rep)
	if len(rep.Sources) != 0 || rep.Settings.Window.D().Minutes() != 2 {
		t.Errorf("after reset %+v", rep)
	}
}

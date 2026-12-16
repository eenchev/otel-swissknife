package e2e

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/clockskew"
	"github.com/eenchev/otel-swissknife/internal/mcpserver"
)

// The sample spans are from 2023, so they are late; a span from the
// future is ahead.
func TestClockSkewAPI(t *testing.T) {
	proxy := start(t, "async")
	req := sampleTraces()
	sp := req.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans()[0]
	future := uint64(time.Now().Add(time.Hour).UnixNano())
	sp.StartTimeUnixNano, sp.EndTimeUnixNano = future, future
	if _, err := exportTraces(t, proxy.grpcAddr, req); err != nil {
		t.Fatal(err)
	}
	url := proxy.api.URL + "/api/v1/clockskew"
	var rep clockskew.Report
	eventually(t, "the clock-skew row", func() bool {
		getJSON(t, url+"?signal=traces", &rep)
		return len(rep.Sources) == 1 && rep.Sources[0].Items == 2
	})
	if s := rep.Sources[0]; s.Status != clockskew.StatusAhead || s.Ahead != 1 || s.Late != 1 || s.Service != "checkout" {
		t.Errorf("source %+v", s)
	}
	if code, _ := putJSON(t, url+"/settings", map[string]any{"max_delay": "-1s"}); code != http.StatusBadRequest {
		t.Errorf("negative: %d", code)
	}
	if code, out := putJSON(t, url+"/settings", map[string]any{"future_tolerance": "2h"}); code != http.StatusOK ||
		!strings.Contains(string(out), `"future_tolerance":"2h0m0s"`) {
		t.Errorf("settings: %d %s", code, out)
	}
	res, err := http.Get(url + "?signal=nope")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad signal: %d", res.StatusCode)
	}
	if !strings.Contains(get(t, proxy.api.URL+"/metrics"),
		`otel_swissknife_clock_skew_items_total{signal="traces",kind="ahead"} 1`) {
		t.Error("metric")
	}

	hs, _ := mcpServer(t, func(c *mcpserver.Config) { c.Proxy.URL = proxy.api.URL })
	cs := mcpSession(t, hs.URL)
	if out, isErr := callText(t, cs, "get_clock_skew", map[string]any{"signal": "traces"}); isErr ||
		!strings.Contains(out, `"status":"ahead"`) {
		t.Errorf("get_clock_skew: %v %s", isErr, out)
	}
	if _, isErr := callText(t, cs, "set_clock_skew_settings", map[string]any{"body": map[string]any{"max_delay": "1h"}}); isErr {
		t.Error("set_clock_skew_settings")
	}
	if _, isErr := callText(t, cs, "reset_clock_skew", nil); isErr {
		t.Error("reset_clock_skew")
	}
	getJSON(t, url, &rep)
	if len(rep.Sources) != 0 || rep.Settings.MaxDelay.D() != time.Hour {
		t.Errorf("after reset %+v", rep)
	}
}

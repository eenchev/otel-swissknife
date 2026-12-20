package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/mcpserver"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pii"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// The scanner finds an e-mail; one click adds the step that removes it
// from what the backend gets.
func TestPIIScanAndRedact(t *testing.T) {
	backend := start(t, "async")
	proxy := start(t, "primary", grpcDest("main", backend.grpcAddr))
	send := func() {
		req := sampleTraces()
		sp := req.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans()[0]
		sp.Attributes = append(sp.Attributes, testutil.Str("user.email", "jane@example.com"))
		if _, err := exportTraces(t, proxy.grpcAddr, req); err != nil {
			t.Fatal(err)
		}
	}
	send()
	url := proxy.api.URL + "/api/v1/pii?signal=traces"
	var rep pii.Report
	eventually(t, "the finding", func() bool {
		getJSON(t, url, &rep)
		return len(rep.Findings) == 1
	})
	f := rep.Findings[0]
	if f.Kind != pii.Email || f.Key != "user.email" || f.Example != "j************m" {
		t.Fatalf("finding %+v", f)
	}
	target := map[string]any{"signal": "traces", "where": f.Where, "key": f.Key, "kind": f.Kind}
	code, out := postJSON(t, proxy.api.URL+"/api/v1/pii/redact", target)
	if code != http.StatusOK || !strings.Contains(string(out), `"added":true`) {
		t.Fatalf("redact: %d %s", code, out)
	}
	if _, again := postJSON(t, proxy.api.URL+"/api/v1/pii/redact", target); !strings.Contains(string(again), `"added":false`) {
		t.Errorf("second redact: %s", again)
	}
	if code, _ := postJSON(t, proxy.api.URL+"/api/v1/pii/redact", map[string]any{"signal": "traces", "kind": "x"}); code != http.StatusBadRequest {
		t.Errorf("bad target: %d", code)
	}
	// The backend scans in the background: wait for its scan of the first
	// (not redacted) span, so that the reset below does not race with it.
	eventually(t, "the first scan at the backend", func() bool {
		return len(backend.p.PII.Report(model.Traces).Findings) == 1
	})
	backend.p.PII.Reset(model.Traces)
	send()
	eventually(t, "the redacted span at the backend", func() bool {
		return backend.p.Stats.Get(model.Traces).Summary().Items >= 4
	})
	if r := backend.p.PII.Report(model.Traces); len(r.Findings) != 0 {
		t.Errorf("the backend got PII: %+v", r.Findings)
	}
	if !strings.Contains(get(t, proxy.api.URL+"/metrics"), `otel_swissknife_pii_findings_total{signal="traces",kind="email"} 2`) {
		t.Error("metric")
	}

	hs, _ := mcpServer(t, func(c *mcpserver.Config) { c.Proxy.URL = proxy.api.URL })
	cs := mcpSession(t, hs.URL)
	text, isErr := callText(t, cs, "get_pii_findings", map[string]any{"signal": "traces"})
	var got pii.Report
	if isErr || json.Unmarshal([]byte(text), &got) != nil || len(got.Findings) != 1 {
		t.Errorf("get_pii_findings: %v %s", isErr, text)
	}
	if text, isErr = callText(t, cs, "redact_pii", target); isErr || !strings.Contains(text, `"added":false`) {
		t.Errorf("redact_pii: %v %s", isErr, text)
	}
	if _, isErr = callText(t, cs, "reset_pii", map[string]any{"signal": "traces"}); isErr {
		t.Error("reset_pii")
	}
	getJSON(t, url, &rep)
	if len(rep.Findings) != 0 {
		t.Errorf("after reset %+v", rep.Findings)
	}
}

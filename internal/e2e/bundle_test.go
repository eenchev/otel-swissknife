package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/bundle"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/mcpserver"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// A bundle of the live tail has no e-mail; another proxy imports it and
// shows the same spans.
func TestCaptureBundle(t *testing.T) {
	proxy := start(t, "async")
	req := sampleTraces()
	sp := req.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans()[0]
	sp.Attributes = append(sp.Attributes, testutil.Str("user.email", "jane@example.com"), testutil.Str("user.id", "u1"))
	if _, err := exportTraces(t, proxy.grpcAddr, req); err != nil {
		t.Fatal(err)
	}
	base := proxy.api.URL + "/api/v1/captures/tail-traces/bundle"
	var b bundle.Bundle
	eventually(t, "the captured spans", func() bool {
		getJSON(t, base+"?keys=user.id", &b)
		return len(b.Items) == 2
	})
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "jane@example.com") || strings.Contains(string(raw), `"u1"`) ||
		!b.Redaction.Enabled || b.Stats.Items != 2 {
		t.Fatalf("bundle %s", raw)
	}
	var plain bundle.Bundle
	getJSON(t, base+"?redact=false&limit=1", &plain)
	if len(plain.Items) != 1 || plain.Redaction.Enabled {
		t.Errorf("plain bundle: %d items %+v", len(plain.Items), plain.Redaction)
	}
	res, err := http.Get(base + "?download=1")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if cd := res.Header.Get("Content-Disposition"); cd != `attachment; filename="bundle-tail-traces.json"` {
		t.Errorf("Content-Disposition %q", cd)
	}
	if code := get4xx(t, base+"?limit=x"); code != http.StatusBadRequest {
		t.Errorf("bad limit: %d", code)
	}
	if code := get4xx(t, proxy.api.URL+"/api/v1/captures/nope/bundle"); code != http.StatusNotFound {
		t.Errorf("unknown capture: %d", code)
	}

	other := start(t, "async")
	code, out := postJSON(t, other.api.URL+"/api/v1/captures/import", b)
	var ans struct {
		Capture capture.Info `json:"capture"`
		Stats   bundle.Stats `json:"stats"`
	}
	if code != http.StatusOK || json.Unmarshal(out, &ans) != nil || ans.Capture.Buffered != 2 ||
		ans.Capture.Imported == nil || ans.Stats.Items != 2 {
		t.Fatalf("import: %d %s", code, out)
	}
	var page capture.Page
	getJSON(t, other.api.URL+"/api/v1/captures/"+ans.Capture.ID+"/items", &page)
	if len(page.Items) != 2 {
		t.Errorf("imported items: %d", len(page.Items))
	}
	if code, _ := postJSON(t, other.api.URL+"/api/v1/captures/import", map[string]any{"format": "x"}); code != http.StatusBadRequest {
		t.Errorf("bad bundle: %d", code)
	}

	hs, _ := mcpServer(t, func(c *mcpserver.Config) { c.Proxy.URL = other.api.URL })
	cs := mcpSession(t, hs.URL)
	text, isErr := callText(t, cs, "get_capture_bundle", map[string]any{"id": ans.Capture.ID, "limit": 2})
	var viaMCP bundle.Bundle
	if isErr || json.Unmarshal([]byte(text), &viaMCP) != nil || len(viaMCP.Items) != 2 {
		t.Fatalf("get_capture_bundle: %v %.200s", isErr, text)
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(text), &body)
	if text, isErr = callText(t, cs, "import_capture_bundle", map[string]any{"body": body}); isErr ||
		!strings.Contains(text, `"Imported: Imported: Live tail"`) {
		t.Errorf("import_capture_bundle: %v %.300s", isErr, text)
	}
}

func get4xx(t *testing.T, url string) int {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	return res.StatusCode
}

package e2e

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/checks"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/mcpserver"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// Limits set from the API flag data over them in the Checks report and
// in the self-metrics.
func TestLimitsAPI(t *testing.T) {
	proxy := start(t, "async")
	url := proxy.api.URL + "/api/v1/limits"
	if code, out := putJSON(t, url, map[string]any{"max_attribute_value_length": -1}); code != http.StatusBadRequest {
		t.Fatalf("negative limit: %d %s", code, out)
	}
	body := map[string]any{"max_request_size": "100B", "max_attribute_value_length": 8}
	if code, out := putJSON(t, url, body); code != http.StatusOK {
		t.Fatalf("set: %d %s", code, out)
	}
	var got config.Limits
	getJSON(t, url, &got)
	if got.MaxRequestSize != 100 || got.MaxAttributeValueLength != 8 {
		t.Fatalf("limits %+v", got)
	}
	req := sampleTraces()
	sp := req.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans()[0]
	sp.Attributes = append(sp.Attributes, testutil.Str("db.query.text", strings.Repeat("x", 50)))
	if _, err := exportTraces(t, proxy.grpcAddr, req); err != nil {
		t.Fatal(err)
	}
	var rep checks.Report
	eventually(t, "checks", func() bool {
		getJSON(t, proxy.api.URL+"/api/v1/checks?signal=traces", &rep)
		return rep.Checked == 2
	})
	var rules []string
	for _, is := range rep.Issues {
		if is.Level == "limit" {
			rules = append(rules, is.Rule+":"+is.Subject)
		}
	}
	if len(rules) != 2 {
		t.Errorf("limit issues %v", rules)
	}
	res, err := http.Get(proxy.api.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	text, _ := io.ReadAll(res.Body)
	want := `otel_swissknife_limit_violations_total{signal="traces",rule="attribute_value_too_long"} 1`
	if !strings.Contains(string(text), want) {
		t.Errorf("metrics miss %q", want)
	}
}

// Limits changed in the UI are saved to the config file, and a reload
// puts back the limits of the file.
func TestLimitsSaveAndReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "osk.yaml")
	if err := os.WriteFile(path, []byte(localReceivers+"limits:\n  max_attributes: 64\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	n := start(t, "async")
	if err := n.p.SetLimits(cfg.Limits); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer((&api.Server{Core: &app.Core{
		P: n.p, Receivers: n.recv, Config: cfg, Composer: &compose.Sender{P: n.p},
		File: config.NewFile(path),
	}}).Handler())
	t.Cleanup(srv.Close)
	if code, out := putJSON(t, srv.URL+"/api/v1/limits", map[string]any{"max_attributes": 32}); code != http.StatusOK {
		t.Fatalf("set: %d %s", code, out)
	}
	if code, out := postJSON(t, srv.URL+"/api/v1/config/save", map[string]any{}); code != http.StatusOK {
		t.Fatalf("save: %d %s", code, out)
	}
	again, err := config.Load(path)
	if err != nil || again.Limits.MaxAttributes != 32 {
		t.Fatalf("saved limits %+v %v", again.Limits, err)
	}
	if err := os.WriteFile(path, []byte(localReceivers+"limits:\n  max_metric_labels: 27\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := postJSON(t, srv.URL+"/api/v1/config/reload", map[string]any{}); code != http.StatusOK {
		t.Fatalf("reload: %d %s", code, out)
	}
	if l := n.p.Limits(); l.MaxMetricLabels != 27 || l.MaxAttributes != 0 {
		t.Errorf("after reload %+v", l)
	}
}

// The MCP tools read and set the limits.
func TestMCPLimits(t *testing.T) {
	proxy := start(t, "async")
	hs, _ := mcpServer(t, func(c *mcpserver.Config) { c.Proxy.URL = proxy.api.URL })
	cs := mcpSession(t, hs.URL)
	out, isErr := callText(t, cs, "set_limits", map[string]any{"body": map[string]any{"max_metric_labels": 27}})
	if isErr || !strings.Contains(out, `"max_metric_labels":27`) {
		t.Fatalf("set_limits: %v %s", isErr, out)
	}
	if out, isErr = callText(t, cs, "get_limits", nil); isErr || !strings.Contains(out, "27") {
		t.Errorf("get_limits: %v %s", isErr, out)
	}
	if out, isErr = callText(t, cs, "set_limits", map[string]any{"body": map[string]any{"max_attributes": -1}}); !isErr {
		t.Errorf("negative limit: %s", out)
	}
	if proxy.p.Limits().MaxMetricLabels != 27 {
		t.Errorf("limits %+v", proxy.p.Limits())
	}
}

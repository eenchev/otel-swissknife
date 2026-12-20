package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestLintAPI(t *testing.T) {
	n := start(t, "async")
	base := n.api.URL + "/api/v1"
	var out struct {
		Diagnostics []struct {
			Index    int
			Severity string
			Message  string
			Line     int
		}
	}
	code, body := postJSON(t, base+"/lint/collector", map[string]string{"config": "exporters:\n  logging:\n"})
	if err := json.Unmarshal(body, &out); err != nil || code != http.StatusOK {
		t.Fatalf("collector: %d %s", code, body)
	}
	if len(out.Diagnostics) != 2 || out.Diagnostics[1].Line != 2 || out.Diagnostics[1].Severity != "warning" {
		t.Errorf("collector %+v", out)
	}
	code, body = postJSON(t, base+"/lint/collector", map[string]string{"config": strings.Repeat("a", 1<<20+1)})
	if code != http.StatusBadRequest {
		t.Errorf("large: %d %s", code, body)
	}
	code, body = postJSON(t, base+"/lint/ottl", map[string]any{
		"type": "filter", "signal": "logs", "exprs": []string{`severity_number > 9`, "", `body ==`},
	})
	out.Diagnostics = nil
	if err := json.Unmarshal(body, &out); err != nil || code != http.StatusOK {
		t.Fatalf("ottl: %d %s", code, body)
	}
	if len(out.Diagnostics) != 1 || out.Diagnostics[0].Index != 2 || strings.Contains(out.Diagnostics[0].Message, "unable to parse") {
		t.Errorf("ottl %+v", out)
	}
	code, body = postJSON(t, base+"/lint/ottl", map[string]any{
		"type": "filter", "signal": "traces", "context": "span", "exprs": []string{"true", `name == "a"`, `name == "a"`},
	})
	out.Diagnostics = nil
	if err := json.Unmarshal(body, &out); err != nil || code != http.StatusOK {
		t.Fatalf("ottl warnings: %d %s", code, body)
	}
	if len(out.Diagnostics) != 2 || out.Diagnostics[0].Severity != "warning" || out.Diagnostics[1].Index != 2 ||
		!strings.Contains(out.Diagnostics[1].Message, "line 2") {
		t.Errorf("ottl warnings %+v", out)
	}
	if code, _ := postJSON(t, base+"/lint/ottl", map[string]any{"exprs": make([]string, 1001)}); code != http.StatusBadRequest {
		t.Errorf("many: %d", code)
	}
	if code, _ := postJSON(t, base+"/lint/collector", "x"); code != http.StatusBadRequest {
		t.Errorf("bad body: %d", code)
	}
}

func TestLintTargetsAPI(t *testing.T) {
	n := start(t, "async")
	base := n.api.URL + "/api/v1"
	var targets struct {
		Distributions []struct {
			Name     string
			Versions []string
		}
	}
	getJSON(t, base+"/lint/collector/targets", &targets)
	if len(targets.Distributions) < 4 || targets.Distributions[0].Name != "otelcol" ||
		len(targets.Distributions[0].Versions) < 10 {
		t.Fatalf("targets %+v", targets)
	}
	newest := targets.Distributions[0].Versions[0]
	var out struct {
		Diagnostics []struct{ Severity, Message string }
	}
	cfg := "receivers:\n  otlp:\n    protocols:\n      grpc:\nprocessors:\n  delta_to_cumulative:\nexporters:\n  debug:\n" +
		"service:\n  pipelines:\n    metrics:\n      receivers: [otlp]\n      processors: [delta_to_cumulative]\n      exporters: [debug]\n"
	code, body := postJSON(t, base+"/lint/collector", map[string]any{
		"config": cfg, "target": map[string]string{"distribution": "otelcol", "version": newest},
	})
	if err := json.Unmarshal(body, &out); err != nil || code != http.StatusOK {
		t.Fatalf("target: %d %s", code, body)
	}
	if len(out.Diagnostics) == 0 || !strings.Contains(out.Diagnostics[0].Message, "otelcol-contrib") {
		t.Errorf("target diagnostics %+v", out)
	}
	code, body = postJSON(t, base+"/lint/collector", map[string]any{
		"config": cfg, "target": map[string]string{"distribution": "otelcol", "version": "0.1.0"},
	})
	if code != http.StatusBadRequest {
		t.Errorf("bad target: %d %s", code, body)
	}
}

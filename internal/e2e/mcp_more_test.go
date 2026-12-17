package e2e

import (
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/mcpserver"
)

// The Composer helpers, the filter fields, run status, the live config,
// readiness and the resets.
func TestMCPMoreTools(t *testing.T) {
	proxy := start(t, "async")
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Fatal(err)
	}
	hs, _ := mcpServer(t, func(c *mcpserver.Config) { c.Proxy.URL = proxy.api.URL })
	cs := mcpSession(t, hs.URL)
	ok := func(name string, args map[string]any, want string) string {
		t.Helper()
		out, isErr := callText(t, cs, name, args)
		if isErr || !strings.Contains(out, want) {
			t.Errorf("%s: %v %s", name, isErr, out)
		}
		return out
	}
	eventually(t, "the spans in the tail", func() bool {
		out, isErr := callText(t, cs, "get_capture_items", map[string]any{"id": "tail-traces", "limit": 10})
		return !isErr && strings.Contains(out, "checkout")
	})
	ok("get_signal_meta", map[string]any{"signal": "traces"}, "service")
	ok("list_compose_templates", nil, "traces")
	ok("get_compose_template", map[string]any{"signal": "logs"}, "resourceLogs")
	ok("compose_from_capture", map[string]any{"capture": "tail-traces", "all": true}, "resourceSpans")
	ok("list_compose_results", nil, "")
	ok("get_live_config", nil, "destinations")
	ok("get_readiness", nil, `"ready":true`)
	// This proxy has no config file: the proxy refuses autosave, and the tool tells why.
	if out, _ := callText(t, cs, "set_config_autosave", map[string]any{"enabled": false}); !strings.Contains(out, "config file") {
		t.Errorf("autosave: %s", out)
	}
	ok("reset_cardinality", nil, "")
	ok("reset_checks", map[string]any{"signal": "traces"}, "")
	ok("reset_requests", map[string]any{"signal": "traces"}, "")
	if out, isErr := callText(t, cs, "get_load", map[string]any{"id": "nope"}); !isErr {
		t.Errorf("unknown load: %s", out)
	}
	if out, isErr := callText(t, cs, "get_replay", map[string]any{"id": "nope"}); !isErr {
		t.Errorf("unknown replay: %s", out)
	}
	if out, isErr := callText(t, cs, "get_cardinality_metric", map[string]any{"name": "nope"}); isErr &&
		!strings.Contains(out, "404") {
		t.Errorf("cardinality metric: %s", out)
	}
}

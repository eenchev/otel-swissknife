package mcpserver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// notTools are the API operations that have no MCP tool, each with the
// reason. A new API operation needs a tool or a line here.
var notTools = map[string]string{
	"GET /api/v1/captures/{}":        "list_captures gives the same capture info",
	"GET /api/v1/captures/{}/export": "a file download; get_capture_items and get_capture_bundle give the items",
	"GET /api/v1/captures/{}/stream": "a server-sent event stream for the UI; get_capture_rows with after gives the new items",
	"GET /livez":                     "a probe for Kubernetes; get_readiness tells more",
	"GET /metrics":                   "the Prometheus text for scrapers; get_signal_stats and get_overview give the numbers",
	"POST /-/reload":                 "the optional reload endpoint for scripts; reload_config does the same",
}

// Every API operation (api/openapi.json) has an MCP tool or a reason in
// notTools. TestToolsMatchOpenAPI checks the other way.
func TestEveryAPIOperationHasATool(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "api", "openapi.json"))
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(b, &spec); err != nil {
		t.Fatal(err)
	}
	params := regexp.MustCompile(`\{[^}]+\}`)
	key := func(method, path string) string {
		return strings.ToUpper(method) + " " + params.ReplaceAllString(path, "{}")
	}
	ops := map[string]bool{}
	for path, methods := range spec.Paths {
		for m := range methods {
			ops[key(m, path)] = true
		}
	}
	tools := map[string]bool{}
	for _, tl := range allTools() {
		path := tl.path
		if !tl.root {
			path = "/api/v1" + path
		}
		tools[key(tl.method, path)] = true
	}
	var missing []string
	for k := range ops {
		_, skip := notTools[k]
		switch {
		case !tools[k] && !skip:
			missing = append(missing, k)
		case tools[k] && skip:
			t.Errorf("%s has a tool and a line in notTools", k)
		}
	}
	for k := range notTools {
		if !ops[k] {
			t.Errorf("notTools has %s, which the API does not have", k)
		}
	}
	slices.Sort(missing)
	for _, k := range missing {
		t.Errorf("%s has no MCP tool: add one or a reason in notTools", k)
	}
}

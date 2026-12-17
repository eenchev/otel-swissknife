package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eenchev/otel-swissknife/internal/mcpserver"
)

// The MCP server gives the proxy's OpenAPI document as a resource, and
// parts of it with the get_api_schema tool.
func TestMCPAPISchema(t *testing.T) {
	proxy := start(t, "async")
	hs, _ := mcpServer(t, func(c *mcpserver.Config) { c.Proxy.URL = proxy.api.URL; c.ReadOnly = true })
	cs := mcpSession(t, hs.URL)

	res, err := cs.ListResources(t.Context(), nil)
	if err != nil || len(res.Resources) != 1 {
		t.Fatalf("resources: %+v %v", res, err)
	}
	uri := res.Resources[0].URI
	read, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		OpenAPI string         `json:"openapi"`
		Paths   map[string]any `json:"paths"`
	}
	if err := json.Unmarshal([]byte(read.Contents[0].Text), &doc); err != nil || doc.OpenAPI != "3.1.0" ||
		read.Contents[0].MIMEType != "application/json" {
		t.Fatalf("resource: %v %.100s", err, read.Contents[0].Text)
	}

	out, isErr := callText(t, cs, "get_api_schema", nil)
	var idx struct {
		Paths   map[string][]struct{ Method, Summary string } `json:"paths"`
		Schemas []string                                      `json:"schemas"`
	}
	if err := json.Unmarshal([]byte(out), &idx); isErr || err != nil || len(idx.Paths) != len(doc.Paths) {
		t.Fatalf("index: %v %v %.200s", isErr, err, out)
	}
	if ops := idx.Paths["/api/v1/captures"]; len(ops) != 2 || !strings.EqualFold(ops[0].Method, http.MethodGet) || ops[0].Summary == "" {
		t.Errorf("captures in the index: %+v", ops)
	}
	if len(out) > len(read.Contents[0].Text)/4 {
		t.Errorf("the index is %d bytes of %d", len(out), len(read.Contents[0].Text))
	}
	out, isErr = callText(t, cs, "get_api_schema", map[string]any{"path": "/api/v1/captures"})
	if isErr || !strings.Contains(out, `"post"`) || !strings.Contains(out, "capture.Rule") {
		t.Errorf("one path: %v %.200s", isErr, out)
	}
	out, isErr = callText(t, cs, "get_api_schema", map[string]any{"schema": "capture.Record"})
	if isErr || !strings.Contains(out, `"seq"`) {
		t.Errorf("one schema: %v %.200s", isErr, out)
	}
	for _, args := range []map[string]any{{"path": "/nope"}, {"schema": "nope.Nope"}} {
		if out, isErr := callText(t, cs, "get_api_schema", args); !isErr || !strings.Contains(out, "not in the API schema") {
			t.Errorf("%v: %v %s", args, isErr, out)
		}
	}
}

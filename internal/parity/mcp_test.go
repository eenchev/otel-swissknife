package parity

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eenchev/otel-swissknife/internal/mcpserver"
)

const mcpToken = "parity-test-token"

type bearer struct{}

func (bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+mcpToken)
	return http.DefaultTransport.RoundTrip(r)
}

// mcpClient connects a client to an MCP server for the API at url.
func mcpClient(t *testing.T, url string) *mcp.ClientSession {
	t.Helper()
	cfg := mcpserver.DefaultConfig()
	cfg.Auth.Tokens = []string{mcpToken}
	cfg.Proxy.URL = url
	if err := cfg.Validate(false); err != nil {
		t.Fatal(err)
	}
	s, err := mcpserver.New(cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(s.Handler())
	t.Cleanup(hs.Close)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "parity", Version: "1"}, nil).Connect(t.Context(),
		&mcp.StreamableClientTransport{
			Endpoint: hs.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer{}}, DisableStandaloneSSE: true,
		}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func toolNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(res.Tools))
	for _, tl := range res.Tools {
		out = append(out, tl.Name)
	}
	slices.Sort(out)
	return out
}

// mcpStory: an agent has the same tools, and the read tools without
// arguments answer in the same way.
func mcpStory(d *deployment) any {
	d.send(traces(1, "GET /pay"))
	d.captured("GET /pay")
	cs := mcpClient(d.t, d.api)
	res, err := cs.ListTools(d.t.Context(), nil)
	if err != nil {
		d.t.Fatal(err)
	}
	fails := m{}
	for _, tl := range res.Tools {
		schema, _ := tl.InputSchema.(map[string]any)
		if tl.Annotations == nil || !tl.Annotations.ReadOnlyHint || schema["required"] != nil || strings.Contains(tl.Name, "cluster") {
			continue
		}
		ans, err := cs.CallTool(d.t.Context(), &mcp.CallToolParams{Name: tl.Name, Arguments: m{}})
		fails[tl.Name] = err != nil || ans.IsError
	}
	return m{"tools": toolNames(d.t, cs), "fails": fails}
}

package e2e

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eenchev/otel-swissknife/internal/mcpserver"
)

// The MCP server speaks protocol 2026-07-28 (stateless, server/discover)
// and the older versions (initialize) on the same endpoint.
func TestMCPProtocolVersions(t *testing.T) {
	proxy := start(t, "async")
	hs, _ := mcpServer(t, func(c *mcpserver.Config) { c.Proxy.URL = proxy.api.URL })
	for _, version := range []string{"", "2025-11-25", "2025-06-18"} {
		c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
		cs, err := c.Connect(t.Context(), &mcp.StreamableClientTransport{
			Endpoint: hs.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer{mcpToken}}, DisableStandaloneSSE: true,
		}, &mcp.ClientSessionOptions{ProtocolVersion: version})
		if err != nil {
			t.Fatalf("%q: %v", version, err)
		}
		want := version
		if want == "" {
			want = "2026-07-28"
		}
		init := cs.InitializeResult()
		if init.ProtocolVersion != want || init.ServerInfo.Name != "otel-swissknife" || init.ServerInfo.WebsiteURL == "" {
			t.Errorf("%q: %s %+v", version, init.ProtocolVersion, init.ServerInfo)
		}
		tools, err := cs.ListTools(t.Context(), nil)
		if err != nil || len(tools.Tools) == 0 {
			t.Fatalf("%q: tools: %v", version, err)
		}
		if want == "2026-07-28" && (tools.TTLMs <= 0 || tools.CacheScope != "private") {
			t.Errorf("cache hints: %d %q", tools.TTLMs, tools.CacheScope)
		}
		// A JSON object is structured content, and the same JSON as text.
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_overview"})
		if err != nil || res.IsError || res.StructuredContent == nil || len(res.Content) != 1 {
			t.Errorf("%q: get_overview: %v %+v", version, err, res)
		}
		// An unknown argument is a tool error.
		res, err = cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_overview", Arguments: map[string]any{"bogus": 1}})
		if err != nil || !res.IsError {
			t.Errorf("%q: unknown argument: %v %+v", version, err, res)
		}
		_ = cs.Close()
	}
	res, err := http.Get(hs.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	for _, want := range []string{
		`otel_swissknife_mcp_requests_total{method="tools/call",protocol_version="2026-07-28"} 2`,
		`otel_swissknife_mcp_requests_total{method="tools/call",protocol_version="2025-11-25"} 2`,
		`method="server/discover"`,
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("no %s in\n%s", want, body)
		}
	}
}

// A stateless server has no sessions: GET (the old SSE stream) is 405.
func TestMCPStateless(t *testing.T) {
	hs, _ := mcpServer(t, func(*mcpserver.Config) {})
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, hs.URL+"/mcp", http.NoBody)
	req.Header.Set("Authorization", "Bearer "+mcpToken)
	req.Header.Set("Accept", "text/event-stream")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusMethodNotAllowed || res.Header.Get("Mcp-Session-Id") != "" {
		t.Errorf("GET: %d %v", res.StatusCode, res.Header)
	}
}

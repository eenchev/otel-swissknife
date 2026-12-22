package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const testTraceparent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

func TestWithTrace(t *testing.T) {
	ctx := withTrace(context.Background(), map[string]any{
		"traceparent": testTraceparent, "tracestate": "a=b", "baggage": strings.Repeat("x", maxTraceValue+1),
	})
	h := traceHeaders(ctx)
	if h.Get("traceparent") != testTraceparent || h.Get("tracestate") != "a=b" || h.Get("baggage") != "" {
		t.Errorf("headers: %v", h)
	}
	if got := traceID(ctx); got != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Errorf("trace ID %q", got)
	}
	for _, meta := range []map[string]any{nil, {"traceparent": "bogus\r\nX: y"}, {"traceparent": 1}} {
		if ctx := withTrace(context.Background(), meta); traceHeaders(ctx) != nil || traceID(ctx) != "" {
			t.Errorf("%v: trace context kept", meta)
		}
	}
}

// The trace context of _meta goes to the proxy as HTTP headers.
func TestTraceToProxy(t *testing.T) {
	got := make(chan string, 1)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- r.Header.Get("traceparent")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer api.Close()
	cfg := DefaultConfig()
	cfg.Proxy.URL = api.URL
	s, err := New(cfg, "v")
	if err != nil {
		t.Fatal(err)
	}
	ctx := withTrace(context.Background(), map[string]any{"traceparent": testTraceparent})
	if _, err := s.call(ctx, tool{method: http.MethodGet, path: "/overview"}, nil); err != nil {
		t.Fatal(err)
	}
	if tp := <-got; tp != testTraceparent {
		t.Errorf("traceparent %q", tp)
	}
}

func TestToolResult(t *testing.T) {
	res, out, err := toolResult(json.RawMessage(`{"a":1}`))
	if err != nil || res != nil || string(out.(json.RawMessage)) != `{"a":1}` {
		t.Errorf("object: %v %v %v", res, out, err)
	}
	res, out, _ = toolResult(json.RawMessage(`[1,2]`))
	if out != nil || res.Content[0].(*mcp.TextContent).Text != "[1,2]" {
		t.Errorf("array: %v %v", res, out)
	}
}

func TestSetCacheable(t *testing.T) {
	var c mcp.Cacheable
	setCacheable(context.Background(), &mcp.ListToolsRequest{}, &c)
	if c.TTLMs != readTTLMs || c.CacheScope != "private" { // the list changes with the rights
		t.Errorf("list: %+v", c)
	}
	setCacheable(context.Background(), &mcp.ListResourcesRequest{}, &c)
	if c.TTLMs != listTTLMs {
		t.Errorf("resources: %+v", c)
	}
	setCacheable(context.Background(), &mcp.ReadResourceRequest{}, &c)
	if c.TTLMs != readTTLMs {
		t.Errorf("read: %+v", c)
	}
}

func TestCountRequests(t *testing.T) {
	s, err := New(DefaultConfig(), "v")
	if err != nil {
		t.Fatal(err)
	}
	next := func(context.Context, string, mcp.Request) (mcp.Result, error) { return &mcp.ListToolsResult{}, nil }
	h := s.countRequests(next)
	meta := mcp.Meta{mcp.MetaKeyProtocolVersion: "2026-07-28"}
	_, _ = h(context.Background(), "tools/list", &mcp.ListToolsRequest{Params: &mcp.ListToolsParams{Meta: meta}})
	_, _ = h(context.Background(), "evil/new-series", &mcp.ListToolsRequest{Params: &mcp.ListToolsParams{
		Meta: mcp.Meta{mcp.MetaKeyProtocolVersion: "1999-01-01"},
	}})
	rec := httptest.NewRecorder()
	s.metrics.serve(rec, httptest.NewRequest(http.MethodGet, "/metrics", http.NoBody))
	body := rec.Body.String()
	for _, want := range []string{
		`otel_swissknife_mcp_requests_total{method="tools/list",protocol_version="2026-07-28"} 1`,
		`otel_swissknife_mcp_requests_total{method="other",protocol_version="other"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("no %s in\n%s", want, body)
		}
	}
}

// The tool input schemas refuse unknown arguments.
func TestToolSchemaStrict(t *testing.T) {
	for _, tl := range allTools() {
		if sch := mcpTool(tl).InputSchema; sch == nil {
			t.Fatalf("%s: no schema", tl.name)
		}
	}
	raw, err := json.Marshal(mcpTool(allTools()[0]).InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"additionalProperties":false`) {
		t.Errorf("schema: %s", raw)
	}
}

// The sequence numbers are numbers in the API, not strings.
func TestArrayItemTypes(t *testing.T) {
	want := map[string]string{"compose_from_capture": "seqs integer", "lint_ottl": "exprs string"}
	for _, tl := range allTools() {
		name, typ, _ := strings.Cut(want[tl.name], " ")
		if name == "" {
			continue
		}
		delete(want, tl.name)
		sch, ok := mcpTool(tl).InputSchema.(*jsonschema.Schema)
		if !ok || sch.Properties[name].Items.Type != typ {
			t.Errorf("%s: %s is not an array of %s", tl.name, name, typ)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing tools: %v", want)
	}
}

// allowed_hosts refuses other names on a public address (DNS rebinding).
func TestAllowedHosts(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Listen, cfg.Auth.NoAuth = "0.0.0.0:8090", true
	cfg.AllowedHosts = []string{"mcp.example.com"}
	if err := cfg.Validate(false); err != nil {
		t.Fatal(err)
	}
	s, err := New(cfg, "v")
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]int{
		"mcp.example.com": http.StatusOK, "10.1.2.3:8090": http.StatusOK, "evil.example": http.StatusForbidden,
	} {
		r := httptest.NewRequest(http.MethodGet, "/healthz", http.NoBody)
		r.Host = host
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, r)
		if rec.Code != want {
			t.Errorf("%s: %d", host, rec.Code)
		}
	}
	cfg.AllowedHosts = []string{"https://mcp.example.com"}
	if err := cfg.Validate(false); err == nil {
		t.Error("a URL in allowed_hosts is accepted")
	}
}

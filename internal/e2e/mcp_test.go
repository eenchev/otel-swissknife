package e2e

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/mcpserver"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

const mcpToken = "0123456789abcdef-token"

// mcpServer starts the MCP server on HTTP for the proxy at proxyURL.
func mcpServer(t *testing.T, mut func(*mcpserver.Config)) (hs *httptest.Server, s *mcpserver.Server) {
	t.Helper()
	cfg := mcpserver.DefaultConfig()
	cfg.Auth.Tokens = []mcpserver.Token{{Token: mcpToken, Role: mcpserver.RoleWrite}}
	mut(&cfg)
	if err := cfg.Validate(false); err != nil {
		t.Fatal(err)
	}
	s, err := mcpserver.New(cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	hs = httptest.NewServer(s.Handler())
	t.Cleanup(hs.Close)
	return hs, s
}

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func mcpSession(t *testing.T, url string) *mcp.ClientSession {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := c.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: url + "/mcp", HTTPClient: &http.Client{Transport: bearer{mcpToken}}, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// callText calls a tool and returns its text, or fails on a tool error.
func callText(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String(), res.IsError
}

func TestMCP(t *testing.T) {
	proxy := start(t, "async")
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Fatal(err)
	}
	hs, _ := mcpServer(t, func(c *mcpserver.Config) { c.Proxy.URL = proxy.api.URL })
	cs := mcpSession(t, hs.URL)

	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(tools.Tools))
	for _, tl := range tools.Tools {
		names = append(names, tl.Name)
		if tl.Name == "get_overview" && !tl.Annotations.ReadOnlyHint {
			t.Error("get_overview is not read-only")
		}
		if tl.Name == "delete_capture" && (tl.Annotations.ReadOnlyHint || !*tl.Annotations.DestructiveHint) {
			t.Error("delete_capture is not a destructive write")
		}
	}
	for _, want := range []string{"get_overview", "get_capture_items", "lint_collector_config", "create_capture"} {
		if !slices.Contains(names, want) {
			t.Errorf("no tool %s in %v", want, names)
		}
	}

	eventually(t, "the spans in the tail", func() bool {
		out, isErr := callText(t, cs, "get_capture_items", map[string]any{"id": "tail-traces", "limit": 10})
		return !isErr && strings.Contains(out, "checkout")
	})
	out, isErr := callText(t, cs, "lint_collector_config", map[string]any{"config": "exporters:\n  logging:\n"})
	if isErr || !strings.Contains(out, "logging exporter was removed") {
		t.Errorf("lint: %v %s", isErr, out)
	}
	out, isErr = callText(t, cs, "create_capture", map[string]any{"body": map[string]any{
		"id": "mcp", "signal": "traces", "match": []map[string]any{{"field": "error", "op": "eq", "value": "true"}},
	}})
	if isErr {
		t.Fatalf("create_capture: %s", out)
	}
	out, _ = callText(t, cs, "list_captures", map[string]any{"signal": "traces"})
	if !strings.Contains(out, `"mcp"`) {
		t.Errorf("list_captures: %s", out)
	}
	// Errors of the proxy and of the arguments come back as tool errors.
	if out, isErr = callText(t, cs, "get_capture_items", map[string]any{"id": "nope"}); !isErr || !strings.Contains(out, "404") {
		t.Errorf("unknown capture: %v %s", isErr, out)
	}
	if out, isErr = callText(t, cs, "capture_action", map[string]any{"id": "mcp", "action": "explode"}); !isErr {
		t.Errorf("bad enum: %s", out)
	}
	if _, isErr = callText(t, cs, "capture_action", map[string]any{"id": "mcp", "action": "pause"}); isErr {
		t.Error("pause failed")
	}
	out, isErr = callText(t, cs, "diff_captures", map[string]any{
		"a": map[string]any{"capture": "tail-traces"}, "b": map[string]any{"capture": "mcp"}, "signal": "traces",
	})
	if isErr || !strings.Contains(out, `"missing"`) {
		t.Errorf("diff_captures: %v %s", isErr, out)
	}
	out, isErr = callText(t, cs, "preview_span_metrics", map[string]any{
		"settings": map[string]any{"histogram": map[string]any{"type": "exponential"}},
	})
	if isErr || !strings.Contains(out, "traces.span.metrics.calls") {
		t.Errorf("preview_span_metrics: %v %s", isErr, out)
	}

	// The metrics count the calls.
	body := get(t, hs.URL+"/metrics")
	for _, want := range []string{
		`otel_swissknife_mcp_tool_calls_total{tool="create_capture",result="ok"} 1`,
		`otel_swissknife_mcp_tool_calls_total{tool="get_capture_items",result="rejected"} 1`,
		`otel_swissknife_mcp_build_info{version="test"} 1`,
		`otel_swissknife_mcp_tool_call_duration_seconds_bucket{tool="create_capture",result="ok",le="+Inf"} 1`,
		`otel_swissknife_mcp_tool_call_duration_seconds_count{tool="create_capture",result="ok"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics lack %q:\n%s", want, body)
		}
	}
	// Without the token: 401, counted.
	res, err := http.Post(hs.URL+"/mcp", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("no token: %d", res.StatusCode)
	}
	if !strings.Contains(get(t, hs.URL+"/metrics"), "otel_swissknife_mcp_unauthorized_requests_total 1") {
		t.Error("the 401 is not counted")
	}
}

func get(t *testing.T, url string) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

func TestMCPReadOnly(t *testing.T) {
	proxy := start(t, "async")
	_, s := mcpServer(t, func(c *mcpserver.Config) { c.Proxy.URL = proxy.api.URL; c.ReadOnly = true })
	for _, n := range s.Tools() {
		if strings.HasPrefix(n, "create_") || strings.HasPrefix(n, "delete_") || n == "set_processors" {
			t.Errorf("read-only server has %s", n)
		}
	}
	// stdio-like in-memory session: a write tool is unknown.
	ct, st := mcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _ = s.Serve(ctx, st) }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	if res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "delete_capture", Arguments: map[string]any{"id": "x"}}); err == nil && !res.IsError {
		t.Error("read-only server ran delete_capture")
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "list_destinations"})
	if err != nil || res.IsError {
		t.Fatalf("list_destinations: %v %+v", err, res)
	}
}

// The MCP server reaches a proxy that wants mTLS and basic auth.
func TestMCPToProxyMTLS(t *testing.T) {
	certs := testutil.NewCerts(t)
	proxy := start(t, "async")
	stls := config.ServerTLS{CertFile: certs.ServerCert, KeyFile: certs.ServerKey, ClientCAFile: certs.CA}
	tc, err := stls.ServerConfig()
	if err != nil {
		t.Fatal(err)
	}
	inner := proxy.api.Config.Handler
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "mcp" || p != "secret" {
			http.Error(w, `{"error":"sign in"}`, http.StatusUnauthorized)
			return
		}
		inner.ServeHTTP(w, r)
	})}
	go func() { _ = hs.Serve(tls.NewListener(ln, tc)) }()
	t.Cleanup(func() { _ = hs.Close() })
	proxyURL := "https://" + ln.Addr().String()

	call := func(mut func(*mcpserver.Proxy)) (string, bool) {
		hs, _ := mcpServer(t, func(c *mcpserver.Config) {
			c.Proxy = mcpserver.Proxy{
				URL: proxyURL, Username: "mcp", Password: "secret", Timeout: config.Duration(5e9),
				TLS: config.TLS{CAFile: certs.CA, CertFile: certs.ClientCert, KeyFile: certs.ClientKey},
			}
			mut(&c.Proxy)
		})
		return callText(t, mcpSession(t, hs.URL), "list_destinations", nil)
	}
	if out, isErr := call(func(*mcpserver.Proxy) {}); isErr || !strings.Contains(out, "destinations") {
		t.Errorf("mTLS: %v %s", isErr, out)
	}
	if out, isErr := call(func(p *mcpserver.Proxy) { p.TLS.CertFile, p.TLS.KeyFile = "", "" }); !isErr {
		t.Errorf("without a client certificate: %s", out)
	}
	if out, isErr := call(func(p *mcpserver.Proxy) { p.Password = "wrong" }); !isErr || !strings.Contains(out, "401") {
		t.Errorf("wrong password: %v %s", isErr, out)
	}
}

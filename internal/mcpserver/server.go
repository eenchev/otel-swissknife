package mcpserver

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Server is the MCP server and its HTTP endpoints.
type Server struct {
	cfg     Config
	api     *client
	mcp     *mcp.Server
	metrics *metrics
	tools   []tool
}

// New makes the MCP server. Validate the config first.
func New(cfg Config, version string) (*Server, error) {
	api, err := newClient(cfg.Proxy)
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, api: api, metrics: newMetrics(version)}
	s.mcp = mcp.NewServer(&mcp.Implementation{
		Name: "otel-swissknife", Title: "OTEL SwissKnife", Version: version,
		Description: "Inspect and troubleshoot the OTLP traffic of an otel-swissknife proxy.",
	}, &mcp.ServerOptions{Instructions: instructions(cfg.ReadOnly)})
	s.tools = append(s.tools, readTools...)
	s.tools = append(s.tools, moreReadTools...)
	if !cfg.ReadOnly {
		s.tools = append(s.tools, writeTools...)
		s.tools = append(s.tools, moreWriteTools...)
	}
	for _, t := range s.tools {
		mcp.AddTool(s.mcp, mcpTool(t), s.handler(t))
	}
	s.mcp.AddResource(apiSchemaResource, s.readAPISchema)
	return s, nil
}

func instructions(readOnly bool) string {
	s := "These tools work on a running otel-swissknife, an OTLP proxy that shows the telemetry that " +
		"passes through it. Start with get_overview. To find data, use list_captures and get_capture_items " +
		"(the live tail of each signal is tail-traces, tail-metrics or tail-logs)."
	if readOnly {
		return s + " This server is read-only: it cannot change the proxy."
	}
	return s + " Tools that change the proxy are marked as not read-only."
}

// Tools gives the names of the tools the server has.
func (s *Server) Tools() []string {
	out := make([]string, len(s.tools))
	for i, t := range s.tools {
		out[i] = t.name
	}
	return out
}

func mcpTool(t tool) *mcp.Tool {
	sch := &jsonschema.Schema{Type: tObject, Properties: map[string]*jsonschema.Schema{}}
	for _, p := range t.params {
		ps := &jsonschema.Schema{Type: p.typ, Description: p.desc}
		for _, e := range p.enum {
			ps.Enum = append(ps.Enum, e)
		}
		if p.typ == tArray {
			ps.Items = &jsonschema.Schema{Type: tString}
		}
		sch.Properties[p.name] = ps
		if p.required {
			sch.Required = append(sch.Required, p.name)
		}
	}
	open := t.network
	destructive := t.destructive
	return &mcp.Tool{
		Name: t.name, Title: t.title, Description: t.desc, InputSchema: sch,
		Annotations: &mcp.ToolAnnotations{
			Title: t.title, ReadOnlyHint: !t.write, DestructiveHint: &destructive, OpenWorldHint: &open,
			IdempotentHint: !t.write,
		},
	}
}

// handler makes the API call of a tool from its arguments.
func (s *Server) handler(t tool) mcp.ToolHandlerFor[map[string]any, any] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
		t0 := time.Now()
		out, err := s.call(ctx, t, args)
		s.metrics.observe(t.name, err, time.Since(t0))
		if err != nil {
			slog.InfoContext(ctx, "tool failed", "tool", t.name, "err", err)
			return nil, nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(out)}}}, nil, nil
	}
}

func (s *Server) call(ctx context.Context, t tool, args map[string]any) (json.RawMessage, error) {
	path, q, body, err := build(t, args)
	if err != nil {
		return nil, err
	}
	if !t.root {
		path = "/api/v1" + path
	}
	out, err := s.api.send(ctx, t.method, path, q, body, t.root)
	if err != nil || t.pick == nil {
		return out, err
	}
	return t.pick(out, args)
}

// build makes the path, the query and the body of a tool's call.
func build(t tool, args map[string]any) (path string, q url.Values, body any, err error) {
	path, q = t.path, url.Values{}
	fields := map[string]any{}
	for _, p := range t.params {
		v, ok := args[p.name]
		if !ok || v == nil {
			if p.required {
				return "", nil, nil, fmt.Errorf("the argument %s is necessary", p.name)
			}
			continue
		}
		switch p.in { // inLocal arguments are not sent
		case inPath:
			path = strings.Replace(path, "{"+p.name+"}", url.PathEscape(text(v)), 1)
		case inQuery:
			q.Set(p.name, text(v))
		case inBody:
			fields[p.name] = v
		case inWhole:
			if _, ok := v.(map[string]any); !ok {
				return "", nil, nil, fmt.Errorf("the argument %s must be an object", p.name)
			}
			body = v
		}
	}
	if len(fields) > 0 {
		body = fields
	}
	if strings.Contains(path, "{") {
		return "", nil, nil, errors.New("an argument of the path is missing")
	}
	if body == nil && (t.method == http.MethodPost || t.method == http.MethodPut) {
		body = map[string]any{}
	}
	return path, q, body, nil
}

// text writes an argument as it goes in a URL.
func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return fmt.Sprintf("%.0f", x)
	default:
		return fmt.Sprint(x)
	}
}

// RunStdio serves one client on stdin and stdout.
func (s *Server) RunStdio(ctx context.Context) error {
	return s.Serve(ctx, &mcp.StdioTransport{})
}

// Serve serves one client on a transport until ctx is done or the client
// goes away.
func (s *Server) Serve(ctx context.Context, t mcp.Transport) error {
	return s.mcp.Run(ctx, t)
}

// Handler is the HTTP handler: the MCP endpoint (streamable HTTP) behind
// the bearer token, the metrics and a health check.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	// The SDK refuses a non-loopback Host on a loopback listener (DNS
	// rebinding). Cross-origin protection also refuses browser requests
	// from other web pages.
	h := http.NewCrossOriginProtection().Handler(
		mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s.mcp }, nil))
	mux.Handle(s.cfg.Path, s.auth(h))
	if !s.cfg.Metrics.Disabled {
		mux.HandleFunc("GET "+s.cfg.Metrics.Path, s.metrics.serve)
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	return mux
}

// auth checks the bearer token of MCP clients.
func (s *Server) auth(next http.Handler) http.Handler {
	tokens := s.cfg.Auth.Tokens
	if len(tokens) == 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		for _, t := range tokens {
			if ok && subtle.ConstantTimeCompare([]byte(got), []byte(t)) == 1 {
				next.ServeHTTP(w, r)
				return
			}
		}
		s.metrics.unauthorized.Add(1)
		w.Header().Set("WWW-Authenticate", `Bearer realm="otel-swissknife-mcp"`)
		http.Error(w, "a valid bearer token is necessary", http.StatusUnauthorized)
	})
}

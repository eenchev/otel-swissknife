package mcpserver

import (
	"cmp"
	"context"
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

	"github.com/eenchev/otel-swissknife/internal/caller"
	"github.com/eenchev/otel-swissknife/internal/hostguard"
)

// Server is the MCP server and its HTTP endpoints.
type Server struct {
	cfg     Config
	api     *client
	mcp     *mcp.Server // all tools
	read    *mcp.Server // the tools of RoleRead
	auth    *authenticator
	metrics *metrics
	tools   []tool
}

// New makes the MCP server. Validate the config first.
func New(cfg Config, version string) (*Server, error) {
	api, err := newClient(cfg.Proxy)
	if err != nil {
		return nil, err
	}
	tools, err := selectTools(allTools(), cfg.Tools, cfg.ReadOnly)
	if err != nil {
		return nil, err
	}
	auth, err := newAuthenticator(cfg.Auth)
	if err != nil {
		return nil, err
	}
	s := &Server{
		cfg: cfg, api: api, auth: auth, tools: tools,
		metrics: newMetrics(version, cfg.Metrics.Groups[groupRuntime]),
	}
	s.mcp = s.newMCP(tools, version)
	s.read = s.newMCP(onlyRead(tools), version)
	return s, nil
}

// newMCP makes an MCP server with these tools. A client never sees another
// tool, and a call of it is an unknown tool.
func (s *Server) newMCP(tools []tool, version string) *mcp.Server {
	readOnly := readOnly(tools)
	srv := mcp.NewServer(&mcp.Implementation{
		Name: "otel-swissknife", Title: "OTEL SwissKnife", Version: version,
		Description: "Inspect and troubleshoot the OTLP traffic of an otel-swissknife proxy.",
		WebsiteURL:  websiteURL,
		Icons:       []mcp.Icon{{Source: iconURL, MIMEType: "image/png", Sizes: []string{"512x512"}}},
	}, &mcp.ServerOptions{
		Instructions: instructions(access{}, readOnly),
		SetCacheable: setCacheable,
	})
	srv.AddReceivingMiddleware(s.countRequests, s.roleInstructions(readOnly), s.listTools)
	for _, t := range tools {
		mcp.AddTool(srv, mcpTool(t), s.handler(t))
	}
	srv.AddResource(apiSchemaResource, s.readAPISchema)
	return srv
}

// The project page and its logo, for the server info of MCP clients.
const (
	websiteURL = "https://github.com/eenchev/otel-swissknife"
	iconURL    = "https://raw.githubusercontent.com/eenchev/otel-swissknife/main/docs/logo.png"
)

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
			ps.Items = &jsonschema.Schema{Type: cmp.Or(p.items, tString)}
		}
		sch.Properties[p.name] = ps
		if p.required {
			sch.Required = append(sch.Required, p.name)
		}
	}
	open := t.network
	destructive := t.destructive
	// Unknown arguments are an error, not silently dropped.
	sch.AdditionalProperties = &jsonschema.Schema{Not: &jsonschema.Schema{}}
	return &mcp.Tool{
		Name: t.name, Title: t.title, Description: t.desc, InputSchema: sch,
		Annotations: &mcp.ToolAnnotations{
			Title: t.title, ReadOnlyHint: !t.write, DestructiveHint: &destructive, OpenWorldHint: &open,
			IdempotentHint: !t.write,
		},
	}
}

// handler makes the API call of a tool from its arguments. An error is a
// tool error (isError), so the agent sees the message of the proxy.
func (s *Server) handler(t tool) mcp.ToolHandlerFor[map[string]any, any] {
	return func(ctx context.Context, req *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
		ctx = withTrace(ctx, req.Params.GetMeta())
		if req.Extra != nil {
			ctx = caller.With(ctx, req.Extra.Header.Get(caller.Header)) // from authenticator.wrap
		}
		t0 := time.Now()
		out, err := s.call(ctx, t, args)
		d := time.Since(t0)
		s.metrics.observe(t.name, err, d)
		if err != nil {
			slog.InfoContext(ctx, "tool failed", "tool", t.name, "caller", caller.Of(ctx), "err", err,
				"trace_id", traceID(ctx))
			return nil, nil, err
		}
		if t.write {
			slog.InfoContext(ctx, "tool changed the proxy", "tool", t.name, "caller", caller.Of(ctx))
		}
		slog.DebugContext(ctx, "tool call", "tool", t.name, "duration", d, "bytes", len(out), "trace_id", traceID(ctx))
		return toolResult(out)
	}
}

// toolResult gives a JSON object also as structuredContent; the SDK then
// adds the same JSON as text. Other JSON (an array) is text only, because
// clients of the older protocol versions accept only an object there.
func toolResult(out json.RawMessage) (*mcp.CallToolResult, any, error) {
	if len(out) > 0 && out[0] == '{' {
		return nil, out, nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(out)}}}, nil, nil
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

// forRole gives the MCP server with the tools of the client's role.
func (s *Server) forRole(r *http.Request) *mcp.Server {
	if roleOf(r.Context()) == RoleWrite {
		return s.mcp
	}
	return s.read
}

// Handler is the HTTP handler: the MCP endpoint (streamable HTTP) behind
// the client authentication, the OAuth metadata, the metrics (behind metrics.auth
// when it is set) and a health check.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	// Stateless: no sessions, each POST is one whole request. This is the
	// transport of protocol 2026-07-28; clients of older versions still
	// connect with initialize. The SDK refuses a non-loopback Host on a
	// loopback listener (DNS rebinding). Cross-origin protection also
	// refuses browser requests from other web pages.
	h := http.NewCrossOriginProtection().Handler(
		mcp.NewStreamableHTTPHandler(s.forRole, &mcp.StreamableHTTPOptions{
			Stateless: true, PropagateRequestCancellation: true,
		}))
	mux.Handle(s.cfg.Path, s.auth.wrap(s.metrics, h))
	if o := s.cfg.Auth.OAuth; o != nil {
		mux.HandleFunc("GET "+o.metadataPath(), o.serveMetadata)
		if o.metadataPath() != wellKnownPRM {
			mux.HandleFunc("GET "+wellKnownPRM, o.serveMetadata)
		}
	}
	if !s.cfg.Metrics.Disabled {
		mux.Handle("GET "+s.cfg.Metrics.Path, s.metricsHandler())
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	// DNS rebinding: the SDK checks the loopback case of the MCP path;
	// this also covers allowed_hosts and the other paths.
	return hostguard.Wrap(mux, s.cfg.AllowedHosts)
}

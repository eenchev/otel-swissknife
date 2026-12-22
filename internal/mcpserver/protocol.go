package mcpserver

import (
	"context"
	"net/http"
	"regexp"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Parts of the MCP 2026-07-28 spec that the SDK leaves to the server: the
// trace context in _meta, the cache hints of the results and a count of
// the requests by protocol version.

// The trace context keys of _meta (W3C Trace Context and Baggage).
var traceKeys = []string{"traceparent", "tracestate", "baggage"}

// traceparentRE is the W3C traceparent format. Other values are dropped.
var traceparentRE = regexp.MustCompile(`^[0-9a-f]{2}-[0-9a-f]{32}-[0-9a-f]{16}-[0-9a-f]{2}$`)

// maxTraceValue caps tracestate and baggage (W3C: 512 and 8192 bytes).
const maxTraceValue = 8192

type traceKey struct{}

// withTrace keeps the trace context of a request's _meta in ctx. The
// calls to the proxy then send it as HTTP headers.
func withTrace(ctx context.Context, meta map[string]any) context.Context {
	tp, _ := meta["traceparent"].(string)
	if !traceparentRE.MatchString(tp) {
		return ctx
	}
	h := http.Header{}
	for _, k := range traceKeys {
		if v, ok := meta[k].(string); ok && v != "" && len(v) <= maxTraceValue {
			h.Set(k, v)
		}
	}
	return context.WithValue(ctx, traceKey{}, h)
}

func traceHeaders(ctx context.Context) http.Header {
	h, _ := ctx.Value(traceKey{}).(http.Header)
	return h
}

// traceID is the trace ID of the request's trace context, for the logs.
func traceID(ctx context.Context) string {
	if tp := traceHeaders(ctx).Get("traceparent"); tp != "" {
		return tp[3:35]
	}
	return ""
}

// Cache hints (ttlMs, cacheScope). The tool list changes with the rights
// of the user on the proxy; the other lists do not change while the server
// runs. The OpenAPI document changes only with a new proxy
// version. The scope is private: the results are behind the client auth.
const (
	listTTLMs = 5 * 60 * 1000
	readTTLMs = 60 * 1000
)

func setCacheable(_ context.Context, req mcp.Request, c *mcp.Cacheable) {
	c.CacheScope = "private"
	c.TTLMs = listTTLMs
	switch req.(type) {
	case *mcp.ReadResourceRequest, *mcp.ListToolsRequest:
		c.TTLMs = readTTLMs
	}
}

// The methods of the request metric. Other methods count as "other",
// so a client cannot make new series.
var knownMethods = []string{
	"initialize", "notifications/initialized", "server/discover", "ping",
	"tools/list", "tools/call", "resources/list", "resources/read", "resources/templates/list",
	"prompts/list", "subscriptions/listen", "notifications/cancelled",
}

const labelOther = "other"

// countRequests counts the requests by method and protocol version.
func (s *Server) countRequests(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if !slices.Contains(knownMethods, method) {
			method = labelOther
		}
		version := labelOther
		if pv, ok := req.(interface{ ProtocolVersion() string }); ok &&
			slices.Contains(mcp.SupportedProtocolVersions(), pv.ProtocolVersion()) {
			version = pv.ProtocolVersion()
		}
		s.metrics.request(method, version)
		return next(ctx, method, req)
	}
}

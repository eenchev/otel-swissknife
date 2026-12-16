package mcpserver

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Metric names (Prometheus text format). Keep docs/dashboards.md and
// dashboards/otel-swissknife-mcp.json up to date with them.
const (
	metricBuild        = "otel_swissknife_mcp_build_info"
	metricCalls        = "otel_swissknife_mcp_tool_calls_total"
	metricDuration     = "otel_swissknife_mcp_tool_call_duration_seconds"
	metricUnauthorized = "otel_swissknife_mcp_unauthorized_requests_total"
)

// MetricNames gives every series name of /metrics, for the dashboard test.
func MetricNames() []string {
	return []string{
		metricBuild, metricCalls, metricUnauthorized,
		metricDuration + "_sum", metricDuration + "_count",
	}
}

// Results of a tool call.
const (
	resultOK       = "ok"
	resultError    = "error"     // the call did not reach the proxy, or the arguments are wrong
	resultRejected = "rejected"  // the proxy answered 4xx
	resultProxy    = "proxy_err" // the proxy answered 5xx
)

type callKey struct{ tool, result string }

type callStat struct {
	n     uint64
	durNs uint64
}

type metrics struct {
	version      string
	mu           sync.Mutex
	calls        map[callKey]*callStat
	unauthorized atomic.Uint64
}

func newMetrics(version string) *metrics {
	return &metrics{version: version, calls: map[callKey]*callStat{}}
}

func result(err error) string {
	var ae *apiError
	switch {
	case err == nil:
		return resultOK
	case errors.As(err, &ae) && ae.Status >= http.StatusInternalServerError:
		return resultProxy
	case errors.As(err, &ae):
		return resultRejected
	default:
		return resultError
	}
}

func (m *metrics) observe(tool string, err error, d time.Duration) {
	k := callKey{tool, result(err)}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.calls[k]
	if st == nil {
		st = &callStat{}
		m.calls[k] = st
	}
	st.n++
	st.durNs += uint64(d.Nanoseconds()) //nolint:gosec // a duration is not negative
}

func (m *metrics) serve(w http.ResponseWriter, _ *http.Request) {
	var b strings.Builder
	fmt.Fprintf(&b, "# HELP %s Build information of the MCP server.\n# TYPE %s gauge\n", metricBuild, metricBuild)
	fmt.Fprintf(&b, "%s{version=%q} 1\n", metricBuild, m.version)
	fmt.Fprintf(&b, "# HELP %s Tool calls by tool and result.\n# TYPE %s counter\n", metricCalls, metricCalls)
	m.mu.Lock()
	keys := make([]callKey, 0, len(m.calls))
	for k := range m.calls {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b callKey) int { return strings.Compare(a.tool+a.result, b.tool+b.result) })
	for _, k := range keys {
		fmt.Fprintf(&b, "%s{tool=%q,result=%q} %d\n", metricCalls, k.tool, k.result, m.calls[k].n)
	}
	fmt.Fprintf(&b, "# HELP %s Duration of tool calls.\n# TYPE %s summary\n", metricDuration, metricDuration)
	for _, k := range keys {
		st := m.calls[k]
		fmt.Fprintf(&b, "%s_sum{tool=%q,result=%q} %g\n", metricDuration, k.tool, k.result, float64(st.durNs)/1e9)
		fmt.Fprintf(&b, "%s_count{tool=%q,result=%q} %d\n", metricDuration, k.tool, k.result, st.n)
	}
	m.mu.Unlock()
	fmt.Fprintf(&b, "# HELP %s Requests without a valid bearer token.\n# TYPE %s counter\n",
		metricUnauthorized, metricUnauthorized)
	fmt.Fprintf(&b, "%s %d\n", metricUnauthorized, m.unauthorized.Load())
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	_, _ = w.Write([]byte(b.String()))
}

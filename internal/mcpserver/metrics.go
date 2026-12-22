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

	"github.com/eenchev/otel-swissknife/internal/procstat"
)

// Metric names (Prometheus text format). Keep docs/dashboards.md and
// dashboards/mcp/otel-swissknife-mcp.json up to date with them.
const (
	metricBuild        = "otel_swissknife_mcp_build_info"
	metricCalls        = "otel_swissknife_mcp_tool_calls_total"
	metricDuration     = "otel_swissknife_mcp_tool_call_duration_seconds"
	metricUnauthorized = "otel_swissknife_mcp_unauthorized_requests_total"
	metricRequests     = "otel_swissknife_mcp_requests_total"
)

// MetricNames gives every series name of /metrics, for the dashboard test.
func MetricNames() []string {
	return []string{
		metricBuild, metricCalls, metricUnauthorized, metricRequests,
		metricDuration + "_bucket", metricDuration + "_sum", metricDuration + "_count",
	}
}

// durationBounds are the upper bounds (seconds) of the duration histogram.
var durationBounds = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}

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
	// buckets counts the calls by duration bucket; the last is above all bounds.
	buckets []uint64
}

type metrics struct {
	version      string
	runtime      bool // the group runtime is on
	mu           sync.Mutex
	calls        map[callKey]*callStat
	requests     map[reqKey]uint64
	unauthorized atomic.Uint64
}

// reqKey is the label set of the request metric.
type reqKey struct{ method, version string }

// groupRuntime are the Go runtime and process metrics; off by default.
const groupRuntime = "runtime"

func newMetrics(version string, runtime bool) *metrics {
	return &metrics{version: version, runtime: runtime, calls: map[callKey]*callStat{}, requests: map[reqKey]uint64{}}
}

func (m *metrics) request(method, version string) {
	m.mu.Lock()
	m.requests[reqKey{method, version}]++
	m.mu.Unlock()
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
		st = &callStat{buckets: make([]uint64, len(durationBounds)+1)}
		m.calls[k] = st
	}
	st.n++
	st.durNs += uint64(d.Nanoseconds()) //nolint:gosec // a duration is not negative
	i, _ := slices.BinarySearch(durationBounds, d.Seconds())
	st.buckets[i]++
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
	fmt.Fprintf(&b, "# HELP %s Duration of tool calls.\n# TYPE %s histogram\n", metricDuration, metricDuration)
	for _, k := range keys {
		st := m.calls[k]
		cum := uint64(0)
		for i, le := range durationBounds {
			cum += st.buckets[i]
			fmt.Fprintf(&b, "%s_bucket{tool=%q,result=%q,le=\"%g\"} %d\n", metricDuration, k.tool, k.result, le, cum)
		}
		fmt.Fprintf(&b, "%s_bucket{tool=%q,result=%q,le=\"+Inf\"} %d\n", metricDuration, k.tool, k.result, st.n)
		fmt.Fprintf(&b, "%s_sum{tool=%q,result=%q} %g\n", metricDuration, k.tool, k.result, float64(st.durNs)/1e9)
		fmt.Fprintf(&b, "%s_count{tool=%q,result=%q} %d\n", metricDuration, k.tool, k.result, st.n)
	}
	fmt.Fprintf(&b, "# HELP %s MCP requests by method and protocol version.\n# TYPE %s counter\n",
		metricRequests, metricRequests)
	rkeys := make([]reqKey, 0, len(m.requests))
	for k := range m.requests {
		rkeys = append(rkeys, k)
	}
	slices.SortFunc(rkeys, func(a, b reqKey) int { return strings.Compare(a.method+a.version, b.method+b.version) })
	for _, k := range rkeys {
		fmt.Fprintf(&b, "%s{method=%q,protocol_version=%q} %d\n", metricRequests, k.method, k.version, m.requests[k])
	}
	m.mu.Unlock()
	fmt.Fprintf(&b, "# HELP %s Requests without a valid bearer token.\n# TYPE %s counter\n",
		metricUnauthorized, metricUnauthorized)
	fmt.Fprintf(&b, "%s %d\n", metricUnauthorized, m.unauthorized.Load())
	if m.runtime {
		for _, st := range procstat.Read() {
			typ := "gauge"
			if st.Counter {
				typ = "counter"
			}
			fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n%s %g\n", st.Name, st.Help, st.Name, typ, st.Name, st.Value)
		}
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	_, _ = w.Write([]byte(b.String()))
}

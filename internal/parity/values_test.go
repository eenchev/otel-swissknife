package parity

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// The scenarios of this file compare the full answers of the analysis
// pages, not only their fields.

// volatile are the fields that change from run to run: times, durations and
// ids. All other fields must be equal.
var volatile = []string{
	"received", "received_at", "time", "at", "since", "first_seen", "last_seen", "latency_ms", "max_delay_ms",
	"duration_ms", "captured", "raw_horizon", "peer", "rate", "window", "boot_id", "id", "seq",
}

// where are the fields that tell which process has an item: the source of
// the request, and the process that stored it.
var where = []string{"source", "stored_by"}

// value is the full answer to a request, without the volatile fields and the
// fields that tell where Main did it.
func (d *deployment) value(method, path string, body any, drop ...string) any {
	d.t.Helper()
	code, b := d.call(method, path, body)
	return m{"code": code, "answer": d.clean(b, drop...)}
}

func (d *deployment) clean(b []byte, drop ...string) any {
	d.t.Helper()
	text := strings.NewReplacer(d.backend.url, "BACKEND", strings.TrimPrefix(d.otlp, "http://"), "OTLP").Replace(string(b))
	var v any
	if json.Unmarshal([]byte(text), &v) != nil {
		return text
	}
	return without(v, slices.Concat(volatile, whereFields, where, drop))
}

func without(v any, drop []string) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if slices.Contains(drop, k) {
				delete(x, k)
			} else {
				x[k] = without(e, drop)
			}
		}
	case []any:
		for i := range x {
			x[i] = without(x[i], drop)
		}
	case string:
		// The text of an OTLP request: its spaces are random.
		var inner any
		if strings.HasPrefix(x, "{") && json.Unmarshal([]byte(x), &inner) == nil {
			return without(inner, drop)
		}
	}
	return v
}

// record makes a capture of a signal, and waits until it takes items.
func (d *deployment) record(id, signal string, send func(), want int) {
	d.t.Helper()
	last := uint64(0)
	d.wait("the captures on the analyzers", func() bool { last = d.catalog(); return last > 0 })
	if code, b := d.call(http.MethodPost, "/captures", m{"id": id, "name": id, "signal": signal}); code != http.StatusOK && code != http.StatusCreated {
		d.t.Fatalf("capture %s: %d %s", id, code, b)
	}
	d.wait("the capture "+id+" on the analyzers", func() bool { return d.catalog() > last })
	send()
	d.holds(id, want)
}

// catalog is the revision of the captures that all analyzers have. A
// standalone process has a change at once: it answers a new one each time.
func (d *deployment) catalog() uint64 {
	d.t.Helper()
	var in struct {
		Instances []struct {
			Details struct {
				Analyzer *struct {
					Revision uint64 `json:"definitions_revision"`
				} `json:"analyzer"`
			} `json:"details"`
		} `json:"instances"`
	}
	if code, b := d.call(http.MethodGet, "/cluster/instances?role=analyzer&current=true", nil); code != http.StatusOK ||
		json.Unmarshal(b, &in) != nil {
		return uint64(time.Now().UnixNano())
	}
	least := uint64(0)
	for i, x := range in.Instances {
		if x.Details.Analyzer == nil {
			return 0
		}
		if r := x.Details.Analyzer.Revision; i == 0 || r < least {
			least = r
		}
	}
	return least
}

// holds waits until the capture id has want items.
func (d *deployment) holds(id string, want int) {
	d.t.Helper()
	d.wait("the items of "+id, func() bool {
		var page struct {
			Items []any `json:"items"`
		}
		d.get("/captures/"+id+"/items?limit=1000", &page)
		return len(page.Items) >= want
	})
}

// shop is a trace over three services with an error, a log event and a
// consumer, and a second small trace.
func shop() *coltracepb.ExportTraceServiceRequest {
	server, client := tracepb.Span_SPAN_KIND_SERVER, tracepb.Span_SPAN_KIND_CLIENT
	route := testutil.Str("http.route", "/pay")
	parts := []*coltracepb.ExportTraceServiceRequest{
		testutil.Traces("web", testutil.Span(1, 1, 0, "GET /pay", server, 100, false, route, testutil.Int("http.response.status_code", 200)),
			testutil.Span(1, 2, 1, "POST checkout", client, 80, false, testutil.Str("peer.service", "checkout"))),
		testutil.Traces("checkout", testutil.Span(1, 3, 2, "POST /orders", server, 70, true, testutil.Str("http.route", "/orders"),
			testutil.Str("user.email", "jane@example.com"))),
		testutil.Traces("db", testutil.Span(1, 4, 3, "INSERT", client, 20, false, testutil.Str("db.system.name", "postgresql"))),
		testutil.Traces("admin", testutil.Span(2, 1, 0, "GET /health", server, 1, false, testutil.Str("http.route", "/health"))),
	}
	out := parts[0]
	for _, p := range parts[1:] {
		out.ResourceSpans = append(out.ResourceSpans, p.GetResourceSpans()...)
	}
	return out
}

const shopSpans = 5

// logsOf are logs of a service that belong to the spans of trace id.
func logsOf(service string, trace byte, bodies ...string) *collogspb.ExportLogsServiceRequest {
	req := testutil.Logs(service, logspb.SeverityNumber_SEVERITY_NUMBER_WARN, bodies...)
	span := testutil.Span(trace, 3, 0, "", 0, 0, false)
	for _, r := range req.GetResourceLogs()[0].GetScopeLogs()[0].GetLogRecords() {
		r.TraceId, r.SpanId = span.GetTraceId(), span.GetSpanId()
	}
	return req
}

// traceStory: the trace page puts the spans of all services and the logs of
// the trace together.
func traceStory(d *deployment) any {
	d.record("logs", "logs", func() {
		d.send(shop())
		d.holds("all", shopSpans) // the page has the order of the captures
		d.export("/v1/logs", logsOf("checkout", 1, "card declined", "retry"))
		d.export("/v1/logs", logsOf("web", 9, "another trace"))
	}, 3)
	id := strings.Repeat("01", 16)
	out := m{
		"trace":         d.value(http.MethodGet, "/traces/"+id, nil),
		"unknown trace": d.value(http.MethodGet, "/traces/"+strings.Repeat("0f", 16), nil),
		"bad trace":     d.value(http.MethodGet, "/traces/nope", nil),
		"groups":        d.value(http.MethodGet, "/captures/all/groups", nil),
		"rows":          d.value(http.MethodGet, "/captures/all/rows", nil),
	}
	for name, q := range map[string]string{
		"by trace": "trace_id=" + id, "by service": "service=web", "errors": "errors=true", "text": "q=orders", "by name": "name=INSERT",
	} {
		out[name] = d.value(http.MethodGet, "/captures/all/items?"+q, nil)
	}
	out["logs of the trace"] = d.value(http.MethodGet, "/captures/logs/items?trace_id="+id, nil)
	return out
}

// inOrder sorts the items of an answer: the items of different requests go
// to different partitions, so a cluster does not keep their order.
func inOrder(answer any) any {
	items, _ := answer.(m)["answer"].(m)["items"].([]any)
	slices.SortFunc(items, func(a, b any) int {
		return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) // maps print in key order
	})
	return answer
}

// profileStory: the flame graph and the function table of a capture and of
// one profile.
func profileStory(d *deployment) any {
	d.record("prof", "profiles", func() {
		d.export("/v1development/profiles", testutil.Profiles("checkout", "cpu/nanoseconds", 1,
			testutil.Stack{Frames: []string{"json.Marshal", "handler", "main"}, Value: 70},
			testutil.Stack{Frames: []string{"handler", "main"}, Value: 30}))
		d.export("/v1development/profiles", testutil.Profiles("checkout", "cpu/nanoseconds", 2,
			testutil.Stack{Frames: []string{"gc", "main"}, Value: 50}))
		d.export("/v1development/profiles", testutil.Profiles("web", "alloc_space/bytes", 3,
			testutil.Stack{Frames: []string{"render", "main"}, Value: 4096}))
	}, 3)
	out := m{
		"flame":           d.value(http.MethodGet, "/profiles/flame?capture=prof", nil),
		"flame of a type": d.value(http.MethodGet, "/profiles/flame?capture=prof&sample_type=alloc_space/bytes", nil),
		"functions":       d.value(http.MethodGet, "/profiles/functions?capture=prof&sample_type=cpu/nanoseconds", nil),
		"unknown capture": d.value(http.MethodGet, "/profiles/flame?capture=none", nil),
		"unknown profile": d.value(http.MethodGet, "/profiles/flame?capture=prof&seq=999999", nil),
		"not profiles":    d.value(http.MethodGet, "/profiles/flame?capture=all", nil),
		"items":           inOrder(d.value(http.MethodGet, "/captures/prof/items", nil)),
	}
	d.wait("the live tail", func() bool {
		var f struct {
			Profiles int `json:"profiles"`
		}
		d.get("/profiles/flame", &f)
		return f.Profiles >= 2
	})
	out["live tail"] = d.value(http.MethodGet, "/profiles/flame?sample_type=cpu/nanoseconds", nil)
	return out
}

// compareStory sends a capture to destinations that answer in other ways.
func compareStory(d *deployment) any {
	for name, faults := range map[string]m{
		"good": nil, "bad": {"error_percent": 100, "error_code": "invalid_argument"},
	} {
		hole := m{"name": name, "type": "blackhole"}
		if faults != nil {
			hole["faults"] = faults
		}
		if code, b := d.call(http.MethodPost, "/destinations"+target, hole); code != http.StatusOK && code != http.StatusCreated {
			d.t.Fatalf("destination %s: %d %s", name, code, b)
		}
	}
	d.wait("the destinations", func() bool { return len(d.destinations()) == 3 })
	d.send(shop())
	d.holds("all", shopSpans)
	stored := func() bool {
		return d.code(http.MethodPost, "/compare"+target, m{
			"capture": "all", "destinations": []string{"backend", "good"}, "source": "store",
		}) == http.StatusOK
	}
	d.wait("the items in the store", stored)
	run := func(more m) any {
		spec := m{"capture": "all", "destinations": []string{"backend", "good", "bad"}}
		for k, v := range more {
			spec[k] = v
		}
		return d.value(http.MethodPost, "/compare"+target, spec)
	}
	return m{
		"all": run(nil), "limit": run(m{"limit": 2}), "small batches": run(m{"batch_size": 2}),
		"from the store": run(m{"source": "store"}), "no items": run(m{"to": "2001-01-01T00:00:00Z"}),
		"two times": run(m{"destinations": []string{"good", "good"}}), "unknown": run(m{"destinations": []string{"good", "none"}}),
	}
}

// previewStory: the previews and the simulations on the same items.
func previewStory(d *deployment) any {
	d.send(shop())
	d.holds("all", shopSpans)
	d.wait("the answers of the backend", func() bool { return len(d.items("&status=ok")) == shopSpans })
	step := func(more m) []m {
		s := m{"name": "x", "signal": "traces"}
		for k, v := range more {
			s[k] = v
		}
		return []m{s}
	}
	preview := func(p []m) any {
		return d.value(http.MethodPost, "/processors/preview", m{"signal": "traces", "capture": "all", "processors": p})
	}
	tail := func(policies string, more m) any {
		q := m{"capture": "all", "policies": policies}
		for k, v := range more {
			q[k] = v
		}
		return d.value(http.MethodPost, "/sampling/simulate", q)
	}
	spans := func(settings m) any {
		return d.value(http.MethodPost, "/traces/spanmetrics", m{"capture": "all", "settings": settings})
	}
	simulate := func(draft string) any {
		return d.value(http.MethodPost, "/pipeline/simulate", m{"capture": "all", "draft": draft})
	}
	return m{
		"transform":                     preview(step(m{"type": "transform", "statements": []string{`set(attributes["mark"], name)`}})),
		"filter":                        preview(step(m{"type": "filter", "conditions": []string{`name == "INSERT"`}})),
		"bad OTTL":                      preview(step(m{"type": "transform", "statements": []string{"set("}})),
		"errors":                        tail("- {name: errors, type: status_code, status_code: {status_codes: [ERROR]}}", nil),
		"slow":                          tail("- {name: slow, type: latency, latency: {threshold_ms: 50}}", nil),
		"only":                          tail("- {name: slow, type: latency, latency: {threshold_ms: 50}}", m{"only": "not_sampled", "limit": 1}),
		"bad policy":                    tail("- {name: x, type: smoke}", nil),
		"span metrics":                  spans(m{}),
		"span metrics with a dimension": spans(m{"dimensions": []m{{"name": "http.route"}}}),
		"span metrics, bad":             spans(m{"aggregation_cardinality_limit": -1}),
		"simulate":                      simulate(""),
		"simulate a draft":              simulate("processors:\n  - {name: drop, type: filter, signal: traces, conditions: ['name == \"INSERT\"']}\n"),
		"simulate a bad draft":          simulate("processors: 1\n"),
		"draft":                         d.value(http.MethodGet, "/pipeline/simulate/draft", nil),
		"from capture":                  d.value(http.MethodPost, "/compose/from-capture", m{"capture": "all", "all": true}),
		"diff":                          d.value(http.MethodPost, "/captures/diff", m{"a": m{"capture": "all"}, "b": m{"capture": "all"}}),
		"diff of nothing":               d.value(http.MethodPost, "/captures/diff", m{"a": m{"capture": "all"}, "b": m{"capture": "all", "to": "2001-01-01T00:00:00Z"}}),
	}
}

// contractStory checks a capture against a contract and against the registry
// of the proxy.
func contractStory(d *deployment) any {
	d.send(shop())
	d.holds("all", shopSpans)
	check := func(rule string) any {
		return d.value(http.MethodPost, "/contracts/check", m{"capture": "all", "contract": "version: 1\nname: shop\nrules:\n  - " + rule})
	}
	return m{
		"registry": d.value(http.MethodGet, "/contracts/registry", nil),
		"require":  check("{name: route, signal: traces, require: [http.route]}"),
		"passes":   check("{name: service, signal: traces, require: [resource.service.name]}"),
		"strict":   check("{name: conventions, signal: traces, registry: {strict: true}}"),
		"span":     check("{name: server, signal: traces, when: ['kind == SPAN_KIND_SERVER'], registry: {span: checkout.server}}"),
		"bad":      check("{name: x, signal: smells}"),
	}
}

// counter is a sum with points series of one metric, from is the first pod.
func counter(service, name string, from, points int) *colmetricspb.ExportMetricsServiceRequest {
	dps := make([]*metricspb.NumberDataPoint, points)
	for i := range dps {
		dps[i] = &metricspb.NumberDataPoint{
			TimeUnixNano: 1_700_000_000_000_000_000, Value: &metricspb.NumberDataPoint_AsInt{AsInt: 1},
			Attributes: []*commonpb.KeyValue{testutil.Int("pod", int64(from+i)), testutil.Str("region", "eu")},
		}
	}
	return &colmetricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{
		Resource: testutil.Resource(service),
		ScopeMetrics: []*metricspb.ScopeMetrics{{Metrics: []*metricspb.Metric{{
			Name: name, Unit: "1", Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
				IsMonotonic: true, AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE, DataPoints: dps,
			}},
		}}}},
	}}}
}

// seriesStory: with more analyzers, each one has some of the partitions. The
// series and the values that more than one of them saw count one time.
func seriesStory(d *deployment) any {
	const exports = 20
	for i := range exports {
		d.export("/v1/metrics", counter("shop", "requests", 5*i, 10))
	}
	points := func() int {
		var x struct {
			Points int `json:"points"`
		}
		d.get("/cardinality/metric?name=requests", &x)
		return x.Points
	}
	d.wait("the data points", func() bool { return points() == exports*10 })
	return m{
		"overview": d.value(http.MethodGet, "/cardinality", nil),
		"requests": d.value(http.MethodGet, "/cardinality/metric?name=requests", nil),
	}
}

// insightStory: many small exports, as from many clients. The series, the
// repeated items and the findings are the same, however the exports go to
// the partitions.
func insightStory(d *deployment) any {
	const exports = 20
	for i := range exports {
		// Each export has half of the series of the export before it.
		d.export("/v1/metrics", counter("shop", "requests", 5*i, 10))
		d.export("/v1/metrics", testutil.Gauge("shop", "queue", 3))
		if i%4 == 0 {
			d.send(shop()) // the same spans: duplicates
		}
	}
	type overview struct {
		Metrics []struct {
			Points int `json:"points"`
		} `json:"metrics"`
	}
	d.wait("the data points", func() bool {
		var o overview
		d.get("/cardinality", &o)
		n := 0
		for _, x := range o.Metrics {
			n += x.Points
		}
		return n >= exports*13
	})
	d.wait("the spans", func() bool {
		var r struct {
			Scanned int `json:"scanned"`
		}
		d.get("/pii?signal=traces", &r)
		return r.Scanned >= exports/4*shopSpans
	})
	out := m{
		"unknown metric": d.value(http.MethodGet, "/cardinality/metric?name=none", nil),
		"queue":          d.value(http.MethodGet, "/cardinality/metric?name=queue", nil),
		"requests":       d.value(http.MethodGet, "/cardinality/metric?name=requests", nil),
	}
	for _, p := range []string{"cardinality", "checks", "duplicates", "clockskew", "pii", "map", "stats/traces/attributes", "stats/metrics/attributes"} {
		out[p] = d.value(http.MethodGet, "/"+p, nil, "avg_offset_ms", "min_offset_ms", "max_offset_ms")
	}
	return out
}

// duplicateStory: the copies of an item go to different analyzers.
func duplicateStory(d *deployment) any {
	const copies = 9
	for range copies {
		d.send(shop())
		d.export("/v1/logs", logsOf("checkout", 1, "card declined"))
	}
	// The analyzers exchange their items after a part of the window.
	d.wait("the duplicates", func() bool { return d.duplicates() >= (copies-1)*(shopSpans+1) })
	return m{
		"all": d.value(http.MethodGet, "/duplicates", nil, "remembered"), "logs": d.value(http.MethodGet, "/duplicates?signal=logs", nil, "remembered"),
	}
}

func (d *deployment) duplicates() int {
	var r struct {
		Sources []struct {
			Duplicates int `json:"duplicates"`
		} `json:"sources"`
	}
	d.get("/duplicates", &r)
	n := 0
	for _, s := range r.Sources {
		n += s.Duplicates
	}
	return n
}

// An analyzer that starts again finds the copies of the items from before
// it.
func TestDuplicatesAfterRestart(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("runs the real binary: not with -short, and the race detector does not see it")
	}
	t.Parallel()
	d := newCluster(t)
	d.send(shop())
	d.captured("INSERT")
	d.restart(partAnalysis)
	d.send(shop())
	d.wait("the duplicates", func() bool { return d.duplicates() >= shopSpans })
	if n := d.duplicates(); n != shopSpans {
		t.Errorf("%d duplicates, want %d", n, shopSpans)
	}
}

// configStory: change the config, look at the change, save and reload it. The
// secrets never show.
func configStory(d *deployment) any {
	config := func(path string) (code int, text string) {
		c, b := d.call(http.MethodGet, path, nil)
		return c, string(b)
	}
	hole := m{"name": "hole", "type": "blackhole", "headers": m{"Authorization": "Bearer hush"}}
	out := m{"add": d.code(http.MethodPost, "/destinations"+target, hole)}
	d.wait("the change in the live config", func() bool { return d.runs("ing-1", "hole") })
	out["processors"] = d.code(http.MethodPut, "/processors", m{"processors": []m{
		{"name": "mark", "type": "transform", "signal": "traces", "statements": []string{`set(attributes["mark"], "yes")`}},
	}})
	d.wait("the processor", func() bool { return d.runs("ing-1", "mark") })
	for name, path := range map[string]string{"live": "/config?instance=ing-1", "download": "/config?instance=ing-1&download=true"} {
		code, text := config(path)
		out[name] = m{"code": code, "secret": strings.Contains(text, "hush"), "hole": strings.Contains(text, "hole"), "mark": strings.Contains(text, "mark")}
	}
	for _, p := range []string{"/config/file", "/config/file/download"} {
		code, text := config(p)
		out[p] = m{"code": code, "secret": strings.Contains(text, "hush"), "captures": strings.Contains(text, "id: all")}
	}
	out["save"] = d.value(http.MethodPost, "/config/save", nil, "diff", "path")
	out["autosave"] = d.value(http.MethodPut, "/config/autosave", m{"enabled": true}, "diff", "path")
	out["autosave off"] = d.value(http.MethodPut, "/config/autosave", m{"enabled": false}, "diff", "path")
	out["reload"] = d.value(http.MethodPost, "/config/reload", nil, "diff", "path")
	out["mark after the reload"] = d.runs("ing-1", "mark")
	out["collector config"] = d.value(http.MethodGet, "/collector-config?instance=ing-1", nil)
	return out
}

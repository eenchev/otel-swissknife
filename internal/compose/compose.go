// Package compose builds OTLP requests from templates or captured items,
// applies simple edits, and sends them to a backend so the answer can be
// inspected. Used by the composer and by edit-and-resend.
package compose

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"time"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	colprofilespb "go.opentelemetry.io/proto/otlp/collector/profiles/v1development"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/numutil"
)

// MarkerHeader is added to every composed or resent request. A receiver
// that sees it forwards the request but does not capture it again, so
// replays through the proxy never fill captures with their own copies.
const MarkerHeader = forwarder.MarkerHeader

// --- placeholders ---

var placeholderRe = regexp.MustCompile(`\{\{\s*([a-z_]+)(?::([A-Za-z0-9_-]+))?([+-]\d+(?:ms|s|m|h))?\s*\}\}`)

// Resolve replaces placeholders in an OTLP/JSON text:
//
//	{{now}}, {{now-5s}}   current time in unix nanoseconds (as a string)
//	{{trace_id}}          a new trace id, the same everywhere in this request
//	{{trace_id:b}}        another trace id, the same for every "b"
//	{{span_id}}           a new span id each time
//	{{span_id:root}}      a span id, the same for every "root" (for parent links)
//	{{seq}}               the n-th send when repeating, starting at 1
func Resolve(text string, seq int, now time.Time) (string, error) {
	named := map[string]string{}
	var err error
	out := placeholderRe.ReplaceAllStringFunc(text, func(m string) string {
		p := placeholderRe.FindStringSubmatch(m)
		name, key, offset := p[1], p[2], p[3]
		switch name {
		case "now":
			t := now
			if offset != "" {
				d, e := time.ParseDuration(offset)
				if e != nil {
					err = e
					return m
				}
				t = t.Add(d)
			}
			return strconv.FormatInt(t.UnixNano(), 10)
		case "trace_id", "span_id":
			n := 16
			if name == "span_id" {
				n = 8
			}
			if key == "" && name == "span_id" {
				return randHex(n)
			}
			k := name + ":" + key
			if v, ok := named[k]; ok {
				return v
			}
			named[k] = randHex(n)
			return named[k]
		case "seq":
			return strconv.Itoa(seq)
		}
		err = fmt.Errorf("unknown placeholder %s", m)
		return m
	})
	return out, err
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func randID(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

// --- edits ---

// Edits are simple changes applied to a request before sending.
type Edits struct {
	// ShiftToNow moves all timestamps so the newest one is now, keeping
	// relative offsets.
	ShiftToNow bool `json:"shift_to_now,omitempty"`
	// NewIDs replaces trace and span ids with fresh ones, keeping parent
	// links and log-to-span links consistent.
	NewIDs bool `json:"new_ids,omitempty"`
	// SetResource sets (or with an empty value, deletes) resource
	// attributes on every resource, e.g. {"service.name": "replay"}.
	SetResource map[string]string `json:"set_resource,omitempty"`
}

// Apply changes msg in place.
func Apply(msg proto.Message, e Edits) {
	if len(e.SetResource) > 0 {
		setResource(msg, e.SetResource)
	}
	if e.NewIDs {
		newIDs(msg)
	}
	if e.ShiftToNow {
		shiftToNow(msg, time.Now())
	}
}

// timestamps calls fn with a pointer to every timestamp of the request.
func timestamps(msg proto.Message, fn func(*uint64)) {
	switch m := msg.(type) {
	case *coltracepb.ExportTraceServiceRequest:
		for _, rs := range m.GetResourceSpans() {
			for _, ss := range rs.GetScopeSpans() {
				for _, sp := range ss.GetSpans() {
					spanTimestamps(sp, fn)
				}
			}
		}
	case *colmetricspb.ExportMetricsServiceRequest:
		for _, rm := range m.GetResourceMetrics() {
			for _, sm := range rm.GetScopeMetrics() {
				for _, met := range sm.GetMetrics() {
					metricTimestamps(met, fn)
				}
			}
		}
	case *collogspb.ExportLogsServiceRequest:
		for _, rl := range m.GetResourceLogs() {
			for _, sl := range rl.GetScopeLogs() {
				for _, lr := range sl.GetLogRecords() {
					fn(&lr.TimeUnixNano)
					fn(&lr.ObservedTimeUnixNano)
				}
			}
		}
	case *colprofilespb.ExportProfilesServiceRequest:
		profileTimestamps(m, fn)
	}
}

func spanTimestamps(sp *tracepb.Span, fn func(*uint64)) {
	fn(&sp.StartTimeUnixNano)
	fn(&sp.EndTimeUnixNano)
	for _, ev := range sp.GetEvents() {
		fn(&ev.TimeUnixNano)
	}
}

func metricTimestamps(met *metricspb.Metric, fn func(*uint64)) {
	switch d := met.GetData().(type) {
	case *metricspb.Metric_Gauge:
		for _, p := range d.Gauge.GetDataPoints() {
			fn(&p.StartTimeUnixNano)
			fn(&p.TimeUnixNano)
		}
	case *metricspb.Metric_Sum:
		for _, p := range d.Sum.GetDataPoints() {
			fn(&p.StartTimeUnixNano)
			fn(&p.TimeUnixNano)
		}
	case *metricspb.Metric_Histogram:
		for _, p := range d.Histogram.GetDataPoints() {
			fn(&p.StartTimeUnixNano)
			fn(&p.TimeUnixNano)
		}
	case *metricspb.Metric_ExponentialHistogram:
		for _, p := range d.ExponentialHistogram.GetDataPoints() {
			fn(&p.StartTimeUnixNano)
			fn(&p.TimeUnixNano)
		}
	case *metricspb.Metric_Summary:
		for _, p := range d.Summary.GetDataPoints() {
			fn(&p.StartTimeUnixNano)
			fn(&p.TimeUnixNano)
		}
	}
	exemplars(met, func(e *metricspb.Exemplar) { fn(&e.TimeUnixNano) })
}

// exemplars calls fn for each exemplar of the metric.
func exemplars(met *metricspb.Metric, fn func(*metricspb.Exemplar)) {
	each := func(es []*metricspb.Exemplar) {
		for _, e := range es {
			fn(e)
		}
	}
	for _, p := range met.GetGauge().GetDataPoints() {
		each(p.GetExemplars())
	}
	for _, p := range met.GetSum().GetDataPoints() {
		each(p.GetExemplars())
	}
	for _, p := range met.GetHistogram().GetDataPoints() {
		each(p.GetExemplars())
	}
	for _, p := range met.GetExponentialHistogram().GetDataPoints() {
		each(p.GetExemplars())
	}
}

func shiftToNow(msg proto.Message, now time.Time) {
	var newest uint64
	timestamps(msg, func(t *uint64) {
		if *t > newest {
			newest = *t
		}
	})
	if newest == 0 {
		return
	}
	Shift(msg, time.Duration(now.UnixNano()-numutil.I64(newest)))
}

// Shift moves every timestamp of the request (that is set) by delta.
func Shift(msg proto.Message, delta time.Duration) {
	timestamps(msg, func(t *uint64) {
		if *t != 0 {
			*t = numutil.U64(numutil.I64(*t) + int64(delta))
		}
	})
}

func newIDs(msg proto.Message) { NewIDs().Apply(msg) }

// IDMap gives trace and span ids new random values, the same new value for
// the same old one. Use one map for many requests to keep traces whole.
type IDMap struct{ traces, spans map[string][]byte }

// NewIDs returns an empty id map.
func NewIDs() *IDMap { return &IDMap{traces: map[string][]byte{}, spans: map[string][]byte{}} }

// Apply replaces the ids of msg: of the spans and their links, the logs,
// the exemplars of the metrics and the links of the profiles.
func (x *IDMap) Apply(msg proto.Message) {
	switch m := msg.(type) {
	case *coltracepb.ExportTraceServiceRequest:
		for _, rs := range m.GetResourceSpans() {
			for _, ss := range rs.GetScopeSpans() {
				for _, sp := range ss.GetSpans() {
					x.replace(&sp.TraceId, &sp.SpanId)
					sp.ParentSpanId = newID(x.spans, sp.ParentSpanId, 8)
					for _, l := range sp.GetLinks() {
						x.replace(&l.TraceId, &l.SpanId)
					}
				}
			}
		}
	case *collogspb.ExportLogsServiceRequest:
		for _, rl := range m.GetResourceLogs() {
			for _, sl := range rl.GetScopeLogs() {
				for _, lr := range sl.GetLogRecords() {
					x.replace(&lr.TraceId, &lr.SpanId)
				}
			}
		}
	case *colmetricspb.ExportMetricsServiceRequest:
		x.applyExemplars(m)
	case *colprofilespb.ExportProfilesServiceRequest:
		for _, l := range m.GetDictionary().GetLinkTable() {
			x.replace(&l.TraceId, &l.SpanId)
		}
	}
}

func (x *IDMap) applyExemplars(m *colmetricspb.ExportMetricsServiceRequest) {
	for _, rm := range m.GetResourceMetrics() {
		for _, sm := range rm.GetScopeMetrics() {
			for _, met := range sm.GetMetrics() {
				exemplars(met, func(e *metricspb.Exemplar) { x.replace(&e.TraceId, &e.SpanId) })
			}
		}
	}
}

// replace gives a pair of ids their new values.
func (x *IDMap) replace(trace, span *[]byte) {
	*trace, *span = newID(x.traces, *trace, 16), newID(x.spans, *span, 8)
}

// newID is the new value of id, n random bytes. An empty id, and the zero
// id of the first link of a profile, stay.
func newID(m map[string][]byte, id []byte, n int) []byte {
	if len(bytes.Trim(id, "\x00")) == 0 {
		return id
	}
	k := string(id)
	if v, ok := m[k]; ok {
		return v
	}
	m[k] = randID(n)
	return m[k]
}

func setResource(msg proto.Message, attrs map[string]string) {
	forEachResource(msg, func(r *resourcepb.Resource) {
		for k, v := range attrs {
			kept := r.Attributes[:0]
			for _, kv := range r.Attributes {
				if kv.GetKey() != k {
					kept = append(kept, kv)
				}
			}
			r.Attributes = kept
			if v != "" {
				r.Attributes = append(r.Attributes, strKV(k, v))
			}
		}
	})
}

// --- templates ---

// TemplateKinds lists the templates per signal.
var TemplateKinds = map[model.Signal][]string{
	model.Traces:   {"span", "trace"},
	model.Metrics:  {"gauge", "sum", "histogram", "exponential_histogram", "summary"},
	model.Logs:     {"log"},
	model.Profiles: {"cpu"},
}

const resourceJSON = `"resource": {"attributes": [
        {"key": "service.name", "value": {"stringValue": "otel-swissknife-composer"}},
        {"key": "service.version", "value": {"stringValue": "1.0.0"}}
      ]}`

const scopeJSON = `"scope": {"name": "otel-swissknife/composer", "version": "1"}`

// Template returns an OTLP/JSON request with placeholders.
func Template(sig model.Signal, kind string) (string, error) {
	switch sig {
	case model.Traces:
		return tracesTemplate(kind)
	case model.Metrics:
		return metricsTemplate(kind)
	case model.Logs:
		return logsTemplate(kind)
	case model.Profiles:
		return profilesTemplate(kind)
	}
	return "", fmt.Errorf("unknown signal %q", sig)
}

func tracesTemplate(kind string) (string, error) {
	span := func(name, id, parent, kind, start, end string) string {
		p := ""
		if parent != "" {
			p = `"parentSpanId": "{{span_id:` + parent + `}}", `
		}
		return `{"traceId": "{{trace_id}}", "spanId": "{{span_id:` + id + `}}", ` + p +
			`"name": "` + name + `", "kind": ` + kind +
			`, "startTimeUnixNano": "{{now` + start + `}}", "endTimeUnixNano": "{{now` + end + `}}",
          "attributes": [{"key": "http.request.method", "value": {"stringValue": "GET"}}],
          "status": {"code": 1}}`
	}
	var spans string
	switch kind {
	case "", "span":
		spans = span("GET /hello", "root", "", "2", "-120ms", "")
	case "trace":
		spans = span("GET /checkout", "root", "", "2", "-300ms", "") + ",\n        " +
			span("SELECT orders", "db", "root", "3", "-250ms", "-180ms") + ",\n        " +
			span("POST payments", "pay", "root", "3", "-170ms", "-20ms")
	default:
		return "", fmt.Errorf("unknown traces template %q", kind)
	}
	return `{"resourceSpans": [{
    ` + resourceJSON + `,
    "scopeSpans": [{
      ` + scopeJSON + `,
      "spans": [
        ` + spans + `
      ]
    }]
  }]
}`, nil
}

func metricsTemplate(kind string) (string, error) {
	attrs := `"attributes": [{"key": "host.name", "value": {"stringValue": "composer"}}]`
	var metric string
	switch kind {
	case "", "gauge":
		metric = `{"name": "composer.gauge", "unit": "1",
          "gauge": {"dataPoints": [{` + attrs + `, "timeUnixNano": "{{now}}", "asDouble": 42.5}]}}`
	case "sum":
		metric = `{"name": "composer.requests", "unit": "{request}", "sum": {"aggregationTemporality": 2, "isMonotonic": true,
          "dataPoints": [{` + attrs + `, "startTimeUnixNano": "{{now-1m}}", "timeUnixNano": "{{now}}",
            "asInt": "100"}]}}`
	case "histogram":
		metric = `{"name": "composer.duration", "unit": "ms", "histogram": {"aggregationTemporality": 2,
          "dataPoints": [{` + attrs + `, "startTimeUnixNano": "{{now-1m}}", "timeUnixNano": "{{now}}",
            "count": "10", "sum": 523.4, "min": 3.1, "max": 180.2,
            "explicitBounds": [10, 50, 100], "bucketCounts": ["3", "4", "2", "1"]}]}}`
	case "exponential_histogram":
		metric = `{"name": "composer.latency", "unit": "ms", "exponentialHistogram": {"aggregationTemporality": 2,
          "dataPoints": [{` + attrs + `, "startTimeUnixNano": "{{now-1m}}", "timeUnixNano": "{{now}}",
            "count": "6", "sum": 61.5, "scale": 1, "zeroCount": "0",
            "positive": {"offset": 2, "bucketCounts": ["1", "2", "3"]}}]}}`
	case "summary":
		metric = `{"name": "composer.summary", "unit": "ms", "summary": {
          "dataPoints": [{` + attrs + `, "startTimeUnixNano": "{{now-1m}}", "timeUnixNano": "{{now}}",
            "count": "10", "sum": 250,
            "quantileValues": [{"quantile": 0.5, "value": 20}, {"quantile": 0.99, "value": 95}]}]}}`
	default:
		return "", fmt.Errorf("unknown metrics template %q", kind)
	}
	return `{"resourceMetrics": [{
    ` + resourceJSON + `,
    "scopeMetrics": [{
      ` + scopeJSON + `,
      "metrics": [
        ` + metric + `
      ]
    }]
  }]
}`, nil
}

func logsTemplate(kind string) (string, error) {
	if kind != "" && kind != "log" {
		return "", fmt.Errorf("unknown logs template %q", kind)
	}
	return `{"resourceLogs": [{
    ` + resourceJSON + `,
    "scopeLogs": [{
      ` + scopeJSON + `,
      "logRecords": [{
        "timeUnixNano": "{{now}}", "observedTimeUnixNano": "{{now}}",
        "severityNumber": 9, "severityText": "INFO",
        "body": {"stringValue": "hello from the composer #{{seq}}"},
        "attributes": [{"key": "user.id", "value": {"stringValue": "42"}}],
        "traceId": "{{trace_id}}", "spanId": "{{span_id}}"
      }]
    }]
  }]
}`, nil
}

func strKV(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

func forEachResource(msg proto.Message, fn func(*resourcepb.Resource)) {
	get := func(r *resourcepb.Resource) *resourcepb.Resource {
		if r == nil {
			r = &resourcepb.Resource{}
		}
		fn(r)
		return r
	}
	switch m := msg.(type) {
	case *coltracepb.ExportTraceServiceRequest:
		for _, rs := range m.GetResourceSpans() {
			rs.Resource = get(rs.Resource)
		}
	case *colmetricspb.ExportMetricsServiceRequest:
		for _, rm := range m.GetResourceMetrics() {
			rm.Resource = get(rm.Resource)
		}
	case *collogspb.ExportLogsServiceRequest:
		for _, rl := range m.GetResourceLogs() {
			rl.Resource = get(rl.Resource)
		}
	case *colprofilespb.ExportProfilesServiceRequest:
		for _, rp := range m.GetResourceProfiles() {
			rp.Resource = get(rp.Resource)
		}
	}
}

package compose

import (
	"bytes"
	"strings"
	"testing"
	"time"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	colprofilespb "go.opentelemetry.io/proto/otlp/collector/profiles/v1development"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	profilespb "go.opentelemetry.io/proto/otlp/profiles/v1development"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func TestResolve(t *testing.T) {
	now := time.Unix(100, 0)
	out, err := Resolve(`{{now}} {{now-1s}} {{trace_id}} {{trace_id}} {{span_id:a}} {{span_id:a}} {{span_id}} {{span_id}} {{seq}}`, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Fields(out)
	if f[0] != "100000000000" || f[1] != "99000000000" {
		t.Errorf("now: %v", f[:2])
	}
	if len(f[2]) != 32 || f[2] != f[3] {
		t.Errorf("trace_id should be one 32-hex id per request: %v", f[2:4])
	}
	if len(f[4]) != 16 || f[4] != f[5] || f[6] == f[7] {
		t.Errorf("span ids: %v", f[4:8])
	}
	if f[8] != "7" {
		t.Errorf("seq: %s", f[8])
	}
	if _, err := Resolve("{{bogus}}", 1, now); err == nil {
		t.Error("unknown placeholder should fail")
	}
}

func TestTemplatesAreValid(t *testing.T) {
	for sig, kinds := range TemplateKinds {
		for _, k := range kinds {
			tpl, err := Template(sig, k)
			if err != nil {
				t.Fatal(err)
			}
			text, err := Resolve(tpl, 1, time.Now())
			if err != nil {
				t.Fatalf("%s/%s: %v", sig, k, err)
			}
			msg := model.NewRequest(sig)
			if err := otlpjson.Unmarshal([]byte(text), msg); err != nil {
				t.Fatalf("%s/%s: %v\n%s", sig, k, err, text)
			}
			if model.CountItems(msg) == 0 {
				t.Errorf("%s/%s has no items", sig, k)
			}
		}
	}
	// Parent links in the trace template point at the root span.
	tpl, _ := Template(model.Traces, "trace")
	text, _ := Resolve(tpl, 1, time.Now())
	var req coltracepb.ExportTraceServiceRequest
	_ = otlpjson.Unmarshal([]byte(text), &req)
	spans := req.ResourceSpans[0].ScopeSpans[0].Spans
	if !bytes.Equal(spans[1].ParentSpanId, spans[0].SpanId) || !bytes.Equal(spans[1].TraceId, spans[0].TraceId) {
		t.Error("child span does not point at the root")
	}
}

func TestEdits(t *testing.T) {
	req := testutil.Traces("old",
		testutil.Span(1, 1, 0, "root", tracepb.Span_SPAN_KIND_SERVER, 100, false),
		testutil.Span(1, 2, 1, "child", tracepb.Span_SPAN_KIND_CLIENT, 10, false))
	Apply(req, Edits{ShiftToNow: true, NewIDs: true, SetResource: map[string]string{"service.name": "new", "missing": ""}})
	rs := req.ResourceSpans[0]
	if v, _ := model.LookupAttr(rs.Resource.Attributes, "service.name"); model.AnyToString(v) != "new" || len(rs.Resource.Attributes) != 1 {
		t.Errorf("resource: %v", rs.Resource.Attributes)
	}
	spans := rs.ScopeSpans[0].Spans
	if spans[0].TraceId[0] == 1 && spans[0].TraceId[1] == 1 {
		t.Error("trace id not replaced")
	}
	if !bytes.Equal(spans[1].ParentSpanId, spans[0].SpanId) || !bytes.Equal(spans[0].TraceId, spans[1].TraceId) {
		t.Error("parent link broken by new ids")
	}
	end := time.Unix(0, int64(spans[0].EndTimeUnixNano))
	if time.Since(end) > time.Minute || spans[0].EndTimeUnixNano-spans[0].StartTimeUnixNano != 100_000_000 {
		t.Errorf("shift to now: end %v, duration %d", end, spans[0].EndTimeUnixNano-spans[0].StartTimeUnixNano)
	}
}

// The exemplars of a metric and the links of a profile get the same new
// ids as the spans, and the exemplars the new time.
func TestEditsExemplarsAndLinks(t *testing.T) {
	ids := NewIDs()
	trace, span := bytes.Repeat([]byte{1}, 16), bytes.Repeat([]byte{2}, 8)
	tr := testutil.Traces("a", testutil.Span(1, 2, 0, "x", tracepb.Span_SPAN_KIND_SERVER, 1, false))
	sp := tr.ResourceSpans[0].ScopeSpans[0].Spans[0]
	sp.TraceId, sp.SpanId = trace, span
	ex := &metricspb.Exemplar{TraceId: trace, SpanId: span, TimeUnixNano: 100}
	met := &colmetricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{
		ScopeMetrics: []*metricspb.ScopeMetrics{{Metrics: []*metricspb.Metric{{Data: &metricspb.Metric_Histogram{
			Histogram: &metricspb.Histogram{DataPoints: []*metricspb.HistogramDataPoint{{
				TimeUnixNano: 200, Exemplars: []*metricspb.Exemplar{ex},
			}}},
		}}}}},
	}}}
	prof := &colprofilespb.ExportProfilesServiceRequest{Dictionary: &profilespb.ProfilesDictionary{
		LinkTable: []*profilespb.Link{{TraceId: make([]byte, 16)}, {TraceId: trace, SpanId: span}},
	}}
	ids.Apply(tr)
	ids.Apply(met)
	ids.Apply(prof)
	l := prof.Dictionary.LinkTable
	if bytes.Equal(sp.TraceId, trace) || !bytes.Equal(ex.TraceId, sp.TraceId) || !bytes.Equal(ex.SpanId, sp.SpanId) ||
		!bytes.Equal(l[1].TraceId, sp.TraceId) || !bytes.Equal(l[1].SpanId, sp.SpanId) || !bytes.Equal(l[0].TraceId, make([]byte, 16)) {
		t.Errorf("span %x, exemplar %x, links %v", sp.TraceId, ex.TraceId, l)
	}
	Shift(met, 50)
	if ex.TimeUnixNano != 150 {
		t.Errorf("exemplar time %d", ex.TimeUnixNano)
	}
}

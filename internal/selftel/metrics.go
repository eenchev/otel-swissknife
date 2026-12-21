// Package selftel is the troubleshooter's own telemetry: its metrics (as
// Prometheus text or pushed over OTLP) and its logs (console, optionally
// also over OTLP).
package selftel

import (
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"

	"github.com/eenchev/otel-swissknife/internal/arrow"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/checks"
	"github.com/eenchev/otel-swissknife/internal/clockskew"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/history"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/opamp"
	"github.com/eenchev/otel-swissknife/internal/pii"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/sampling"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// Family is one metric with its samples.
type Family struct {
	Name    string
	Counter bool // else gauge
	Help    string
	Samples []Sample
	// Hists makes the family a histogram (Samples is then unused).
	Hists []HistSample
}

// HistSample is one labelled histogram: per-bucket counts, the last for
// values above every bound.
type HistSample struct {
	Labels []string
	Bounds []float64
	Counts []uint64
	Sum    float64
	Count  uint64
}

// Sample is one labelled value.
type Sample struct {
	Labels []string // key, value, key, value...
	Value  float64
}

func (f *Family) add(v float64, labels ...string) {
	f.Samples = append(f.Samples, Sample{Labels: labels, Value: v})
}

// destMetric is one per-destination metric family.
type destMetric struct {
	name    string
	counter bool
	help    string
	get     func(d forwarder.Status) float64
}

var destMetrics = []destMetric{
	{
		"otel_swissknife_destination_sent_requests_total", true, "Requests delivered to a destination.",
		func(d forwarder.Status) float64 { return float64(d.SentRequests) },
	},
	{
		"otel_swissknife_destination_failed_requests_total", true, "Requests a destination did not accept.",
		func(d forwarder.Status) float64 { return float64(d.FailedReqs) },
	},
	{
		"otel_swissknife_destination_dropped_requests_total", true, "Requests dropped (queue full or destination stopped).",
		func(d forwarder.Status) float64 { return float64(d.DroppedReqs) },
	},
	{
		"otel_swissknife_destination_retries_total", true, "Retried sends.",
		func(d forwarder.Status) float64 { return float64(d.Retries) },
	},
	{
		"otel_swissknife_destination_sent_items_total", true, "Items delivered.",
		func(d forwarder.Status) float64 { return float64(d.SentItems) },
	},
	{
		"otel_swissknife_destination_failed_items_total", true, "Items not delivered.",
		func(d forwarder.Status) float64 { return float64(d.FailedItems) },
	},
	{
		"otel_swissknife_destination_rejected_items_total", true, "Items rejected by the backend in a partial success.",
		func(d forwarder.Status) float64 { return float64(d.RejectedItems) },
	},
	{
		"otel_swissknife_destination_batches_total", true, "Batches sent (destinations with batching on).",
		func(d forwarder.Status) float64 { return float64(d.Batches) },
	},
	{
		"otel_swissknife_destination_queue_depth", false, "Requests waiting in the queue.",
		func(d forwarder.Status) float64 { return float64(d.QueueDepth) },
	},
	{
		"otel_swissknife_destination_avg_latency_seconds", false, "Average send latency since start.",
		func(d forwarder.Status) float64 { return d.AvgLatencyMs / 1000 },
	},
}

// Collect reads the current values of every self metric.
func Collect(p *pipeline.Pipeline, version, revision string) []*Family {
	var out []*Family
	fam := func(name string, counter bool, help string) *Family {
		f := &Family{Name: name, Counter: counter, Help: help}
		out = append(out, f)
		return f
	}
	fam("otel_swissknife_build_info", false, "Build information.").add(1, "version", version, "revision", revision)

	reqs := fam("otel_swissknife_received_requests_total", true, "Export requests received, by signal and transport.")
	items := fam("otel_swissknife_received_items_total", true, "Spans, data points and log records received.")
	bytes := fam("otel_swissknife_received_bytes_total", true, "Payload bytes received (uncompressed).")
	errs := fam("otel_swissknife_received_error_items_total", true,
		"Received spans with status ERROR and logs with severity >= ERROR.")
	rej := fam("otel_swissknife_rejected_requests_total", true,
		"Requests that the proxy refused, by signal and reason (decode, too_large, unauthenticated).")
	for _, sig := range model.AllSignals {
		sum := p.Stats.Get(sig).Summary()
		keys := make([]string, 0, len(sum.ByTransport))
		for k := range sum.ByTransport {
			if !strings.HasSuffix(k, "(rejected)") {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			reqs.add(float64(sum.ByTransport[k]), "signal", string(sig), "transport", k)
		}
		s := string(sig)
		items.add(float64(sum.Items), "signal", s)
		bytes.add(float64(sum.Bytes), "signal", s)
		errs.add(float64(sum.ErrorItems), "signal", s)
		for _, reason := range stats.RejectReasons {
			rej.add(float64(sum.RejectedBy[reason]), "signal", s, "reason", reason)
		}
	}
	out = append(out, findingFamilies(p)...)

	dests := p.Forward.List()
	for _, d := range destMetrics {
		f := fam(d.name, d.counter, d.help)
		for _, x := range dests {
			f.add(d.get(x), "destination", x.Config.Name, "protocol", x.Config.Protocol)
		}
	}
	out = append(out, destHealthFamilies(dests)...)
	out = append(out, processorFamilies(p)...)
	out = append(out, samplingFamilies(p)...)
	out = append(out, arrowFamilies()...)
	out = append(out, destHistograms(dests)...)
	out = append(out, runtimeFamilies()...)

	out = append(out, captureFamilies(p)...)
	fam("otel_swissknife_inspection_dropped_total", true,
		"Requests forwarded but not inspected because the inspection queue was full.").add(float64(p.InspectionDropped()))
	return out
}

// captureFamilies count the matched and held items of each capture, its
// feed rate, and the saves to the capture store.
func captureFamilies(p *pipeline.Pipeline) []*Family {
	var out []*Family
	newFam := func(name string, counter bool, help string) *Family {
		f := &Family{Name: name, Counter: counter, Help: help}
		out = append(out, f)
		return f
	}
	caps := p.Captures.List("")
	matched := newFam("otel_swissknife_capture_matched_total", true, "Items that matched a capture's filter.")
	buffered := newFam("otel_swissknife_capture_buffered_items", false, "Items currently held by a capture.")
	rate := newFam("otel_swissknife_capture_feed_rate", false,
		"Items per second that a capture kept in the last 10 s (the item list asks for a filter above ui.list_rate_limit).")
	for _, c := range caps {
		matched.add(float64(c.Matched), "capture", c.ID, "signal", string(c.Signal))
		buffered.add(float64(c.Buffered), "capture", c.ID, "signal", string(c.Signal))
		if s, err := p.Captures.Session(c.ID); err == nil {
			rate.add(s.Rate(capture.Query{}), "capture", c.ID, "signal", string(c.Signal))
		}
	}
	ok, failed := p.Captures.SaveCounts()
	saves := newFam("otel_swissknife_capture_store_saves_total", true,
		"Saves of a capture with persist: true to the capture store, by result (ok or error).")
	saves.add(float64(ok), "result", "ok")
	saves.add(float64(failed), "result", "error")
	return out
}

// findingFamilies count the PII findings, the clock-skew items, the
// duplicates and the limit violations of each signal.
func findingFamilies(p *pipeline.Pipeline) []*Family {
	piiF := &Family{
		Name: "otel_swissknife_pii_findings_total", Counter: true,
		Help: "Values that look like personal data or secrets, by signal and kind.",
	}
	skew := &Family{
		Name: "otel_swissknife_clock_skew_items_total", Counter: true,
		Help: "Items with a time ahead of the proxy clock, or later than the max delay, by signal and kind.",
	}
	dup := &Family{
		Name: "otel_swissknife_duplicate_items_total", Counter: true,
		Help: "Items received again in the duplicate window, by signal.",
	}
	svcs := &Family{
		Name: "otel_swissknife_active_services",
		Help: "Services that sent items in the last minute, by signal.",
	}
	chk := &Family{
		Name: "otel_swissknife_check_issues_total", Counter: true,
		Help: "Schema and semantic-convention problems (missing service.name, wrong types, deprecated or " +
			"bad names, invalid ids), by signal, rule and level.",
	}
	lim := &Family{
		Name: "otel_swissknife_limit_violations_total", Counter: true,
		Help: "Items and requests over a configured backend limit, by signal and rule.",
	}
	sets := p.AllDetectors() // an analyzer has one set for each partition
	for _, sig := range model.AllSignals {
		s := string(sig)
		t := totalsOf(sets, sig)
		for _, kind := range pii.Kinds {
			piiF.add(float64(t.pii[kind]), "signal", s, "kind", kind)
		}
		skew.add(float64(t.ahead), "signal", s, "kind", clockskew.StatusAhead)
		skew.add(float64(t.late), "signal", s, "kind", clockskew.StatusLate)
		dup.add(float64(t.dups), "signal", s)
		svcs.add(float64(p.Map.Services(sig, time.Now())), "signal", s)
		for _, rule := range checks.LimitRules {
			lim.add(float64(t.limits[rule]), "signal", s, "rule", rule)
		}
		for _, rule := range checks.CheckRules {
			chk.add(float64(t.checks[rule]), "signal", s, "rule", rule, "level", checks.Level(rule))
		}
	}
	return []*Family{piiF, skew, dup, svcs, chk, lim}
}

// arrowFamilies compare the Arrow and the OTLP bytes of the OTel Arrow
// receiver and destinations.
func arrowFamilies() []*Family {
	batches := &Family{
		Name: "otel_swissknife_arrow_batches_total", Counter: true,
		Help: "OTel Arrow batches, by side (receiver or destination), destination and signal.",
	}
	bytes := &Family{
		Name: "otel_swissknife_arrow_bytes_total", Counter: true,
		Help: "Bytes of the OTel Arrow batches (encoding arrow), of the same data as OTLP protobuf (encoding otlp) " +
			"and as OTLP compressed with zstd (encoding otlp_zstd).",
	}
	for _, r := range arrow.Sizes.Rows("") {
		l := []string{"side", r.Side, "destination", r.Name, "signal", string(r.Signal)}
		batches.add(float64(r.Batches), l...)
		bytes.add(float64(r.ArrowBytes), append(l, "encoding", "arrow")...)
		bytes.add(float64(r.OTLPBytes), append(l, "encoding", "otlp")...)
		bytes.add(float64(r.OTLPZstdBytes), append(l, "encoding", "otlp_zstd")...)
	}
	st := arrow.Streams.Report()
	open := &Family{Name: "otel_swissknife_arrow_streams", Help: "Open streams of the OTel Arrow receiver."}
	open.add(float64(st.Open))
	refused := &Family{
		Name: "otel_swissknife_arrow_streams_refused_total", Counter: true,
		Help: "Streams that the OTel Arrow receiver refused because receivers.arrow.max_streams were open.",
	}
	refused.add(float64(st.Refused))
	return []*Family{batches, bytes, open, refused}
}

// OpAMPFamilies are the agents and the messages of the OpAMP server; zero
// when it is off (nil).
func OpAMPFamilies(s *opamp.Server) []*Family {
	st := s.Stats()
	agents := &Family{Name: "otel_swissknife_opamp_agents", Help: "OpAMP agents in the registry, by state."}
	agents.add(float64(st.Connected), "state", "connected")
	agents.add(float64(st.Disconnected), "state", "disconnected")
	msgs := &Family{
		Name: "otel_swissknife_opamp_messages_total", Counter: true,
		Help: "OpAMP messages that the server got from the agents.",
	}
	msgs.add(float64(st.Messages))
	return []*Family{agents, msgs}
}

// HistoryFamilies are the row writes and the stored size of each level of
// the stats history; none when it is off (nil).
func HistoryFamilies(e *history.Engine) []*Family {
	if e == nil {
		return nil
	}
	ok, failed := e.Writes()
	writes := &Family{
		Name: "otel_swissknife_stats_history_writes_total", Counter: true,
		Help: "Rows written to the stats history, by result (ok or error).",
	}
	writes.add(float64(ok), "result", "ok")
	writes.add(float64(failed), "result", "error")
	size := &Family{Name: "otel_swissknife_stats_history_bytes", Help: "Stored size of the stats history, by step."}
	levels, _ := e.Usage()
	for _, l := range levels {
		size.add(float64(l.Bytes), "step", l.Step)
	}
	return []*Family{writes, size}
}

// samplingFamilies are the counters of the head and tail sampler.
func samplingFamilies(p *pipeline.Pipeline) []*Family {
	var st sampling.Stats
	if s := p.Sampler(); s != nil {
		st = s.Stats()
	}
	spans := &Family{
		Name: "otel_swissknife_sampling_spans_total", Counter: true,
		Help: "Forwarded spans that the head and tail samplers kept or dropped.",
	}
	spans.add(float64(st.HeadKeptSpans), "stage", "head", "decision", "kept")
	spans.add(float64(st.HeadDroppedSpans), "stage", "head", "decision", "dropped")
	spans.add(float64(st.TailKeptSpans), "stage", "tail", "decision", "kept")
	spans.add(float64(st.TailDroppedSpans), "stage", "tail", "decision", "dropped")
	traces := &Family{
		Name: "otel_swissknife_tail_sampling_traces_total", Counter: true,
		Help: "Traces that the tail sampler kept or dropped.",
	}
	traces.add(float64(st.TailKeptTraces), "decision", "kept")
	traces.add(float64(st.TailDroppedTrace), "decision", "dropped")
	buf := &Family{
		Name: "otel_swissknife_tail_sampling_buffered_traces",
		Help: "Traces that wait for a tail-sampling decision.",
	}
	buf.add(float64(st.TailBuffered))
	return []*Family{spans, traces, buf}
}

// destHistograms are the opt-in latency, payload and batch histograms.
func destHistograms(dests []forwarder.Status) []*Family {
	if !slices.ContainsFunc(dests, func(d forwarder.Status) bool { return d.Histograms != nil }) {
		return nil
	}
	lat := &Family{Name: "otel_swissknife_destination_send_latency_seconds", Help: "Send latency of each attempt."}
	pay := &Family{Name: "otel_swissknife_destination_payload_bytes", Help: "Protobuf size of each request sent."}
	bat := &Family{Name: "otel_swissknife_destination_batch_items", Help: "Items in each request sent."}
	for _, d := range dests {
		h := d.Histograms
		if h == nil {
			continue
		}
		labels := []string{"destination", d.Config.Name, "protocol", d.Config.Protocol}
		for _, x := range []struct {
			f *Family
			h forwarder.Histogram
		}{{lat, h.Latency}, {pay, h.Payload}, {bat, h.Batch}} {
			x.f.Hists = append(x.f.Hists, HistSample{
				Labels: labels, Bounds: x.h.Bounds, Counts: x.h.Counts, Sum: x.h.Sum, Count: x.h.Count,
			})
		}
	}
	return []*Family{lat, pay, bat}
}

// WritePrometheus writes the families in Prometheus text format.
func WritePrometheus(w io.Writer, fams []*Family) {
	esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
	var b strings.Builder
	for _, f := range fams {
		if f.Hists != nil {
			writeHistogram(&b, f, esc)
			continue
		}
		typ := "gauge"
		if f.Counter {
			typ = "counter"
		}
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", f.Name, f.Help, f.Name, typ)
		for _, s := range f.Samples {
			b.WriteString(f.Name)
			if len(s.Labels) > 0 {
				b.WriteByte('{')
				for i := 0; i+1 < len(s.Labels); i += 2 {
					if i > 0 {
						b.WriteByte(',')
					}
					fmt.Fprintf(&b, `%s="%s"`, s.Labels[i], esc.Replace(s.Labels[i+1]))
				}
				b.WriteByte('}')
			}
			b.WriteByte(' ')
			b.WriteString(strconv.FormatFloat(s.Value, 'g', -1, 64))
			b.WriteByte('\n')
		}
	}
	_, _ = io.WriteString(w, b.String())
}

func labelText(labels []string, esc *strings.Replacer, extra ...string) string {
	all := append(slices.Clone(labels), extra...)
	if len(all) == 0 {
		return ""
	}
	parts := make([]string, 0, len(all)/2)
	for i := 0; i+1 < len(all); i += 2 {
		parts = append(parts, all[i]+`="`+esc.Replace(all[i+1])+`"`)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func writeHistogram(b *strings.Builder, f *Family, esc *strings.Replacer) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s histogram\n", f.Name, f.Help, f.Name)
	for _, h := range f.Hists {
		var cum uint64
		for i, c := range h.Counts {
			cum += c
			le := "+Inf"
			if i < len(h.Bounds) {
				le = strconv.FormatFloat(h.Bounds[i], 'g', -1, 64)
			}
			fmt.Fprintf(b, "%s_bucket%s %d\n", f.Name, labelText(h.Labels, esc, "le", le), cum)
		}
		fmt.Fprintf(b, "%s_sum%s %s\n", f.Name, labelText(h.Labels, esc), strconv.FormatFloat(h.Sum, 'g', -1, 64))
		fmt.Fprintf(b, "%s_count%s %d\n", f.Name, labelText(h.Labels, esc), h.Count)
	}
}

// Resource describes this process in OTLP.
func Resource(version string) *resourcepb.Resource {
	return &resourcepb.Resource{Attributes: []*commonpb.KeyValue{
		strKV("service.name", "otel-swissknife"), strKV("service.version", version),
	}}
}

// ToOTLP converts the families to an OTLP metrics request: counters become
// cumulative monotonic sums starting at start, gauges become gauges.
// Prometheus "_total" suffixes are dropped from names.
func ToOTLP(fams []*Family, start, now time.Time, version string) *colmetricspb.ExportMetricsServiceRequest {
	ms := make([]*metricspb.Metric, 0, len(fams))
	for _, f := range fams {
		dps := make([]*metricspb.NumberDataPoint, 0, len(f.Samples))
		for _, s := range f.Samples {
			dp := &metricspb.NumberDataPoint{
				TimeUnixNano: uint64(now.UnixNano()),
				Value:        &metricspb.NumberDataPoint_AsDouble{AsDouble: s.Value},
			}
			if f.Counter {
				dp.StartTimeUnixNano = uint64(start.UnixNano())
			}
			for i := 0; i+1 < len(s.Labels); i += 2 {
				dp.Attributes = append(dp.Attributes, strKV(s.Labels[i], s.Labels[i+1]))
			}
			dps = append(dps, dp)
		}
		m := &metricspb.Metric{Name: strings.ReplaceAll(strings.TrimSuffix(f.Name, "_total"), "_", "."), Description: f.Help}
		switch {
		case f.Hists != nil:
			m.Data = &metricspb.Metric_Histogram{Histogram: otlpHistogram(f.Hists, start, now)}
		case f.Counter:
			m.Data = &metricspb.Metric_Sum{Sum: &metricspb.Sum{
				IsMonotonic:            true,
				AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE, DataPoints: dps,
			}}
		default:
			m.Data = &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{DataPoints: dps}}
		}
		ms = append(ms, m)
	}
	return &colmetricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{
		Resource: Resource(version),
		ScopeMetrics: []*metricspb.ScopeMetrics{{
			Scope:   &commonpb.InstrumentationScope{Name: "otel-swissknife", Version: version},
			Metrics: ms,
		}},
	}}}
}

func otlpHistogram(hs []HistSample, start, now time.Time) *metricspb.Histogram {
	cumulative := metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE
	out := &metricspb.Histogram{AggregationTemporality: cumulative}
	for _, h := range hs {
		dp := &metricspb.HistogramDataPoint{
			StartTimeUnixNano: uint64(start.UnixNano()), TimeUnixNano: uint64(now.UnixNano()),
			Count: h.Count, Sum: &h.Sum, ExplicitBounds: h.Bounds, BucketCounts: h.Counts,
		}
		for i := 0; i+1 < len(h.Labels); i += 2 {
			dp.Attributes = append(dp.Attributes, strKV(h.Labels[i], h.Labels[i+1]))
		}
		out.DataPoints = append(out.DataPoints, dp)
	}
	return out
}

func strKV(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

// destHealthStates are the states of destination_health.
var destHealthStates = []string{"ok", "failing", "idle", "disabled"}

// destHealthFamilies are the health of each destination (1 for its state,
// 0 for the others) and the faults it injected.
func destHealthFamilies(dests []forwarder.Status) []*Family {
	health := &Family{
		Name: "otel_swissknife_destination_health",
		Help: "Health of a destination: 1 for its state (ok, failing, idle or disabled), 0 for the other states.",
	}
	faults := &Family{
		Name: "otel_swissknife_destination_injected_faults_total", Counter: true,
		Help: "Faults that fault injection added, by kind (error, timeout, partial).",
	}
	for _, d := range dests {
		l := []string{"destination", d.Config.Name, "protocol", d.Config.Protocol}
		for _, st := range destHealthStates {
			v := 0.0
			if d.Health == st {
				v = 1
			}
			health.add(v, append(l, "state", st)...)
		}
		if f := d.Faults; f != nil {
			faults.add(float64(f.Errors), append(l, "kind", "error")...)
			faults.add(float64(f.Timeouts), append(l, "kind", "timeout")...)
			faults.add(float64(f.Partials), append(l, "kind", "partial")...)
		}
	}
	return []*Family{health, faults}
}

// processorFamilies are the counters of each transform and filter step.
func processorFamilies(p *pipeline.Pipeline) []*Family {
	items := &Family{
		Name: "otel_swissknife_processor_items_total", Counter: true,
		Help: "Items that a transform or filter step saw.",
	}
	dropped := &Family{
		Name: "otel_swissknife_processor_dropped_items_total", Counter: true,
		Help: "Items that a filter step dropped from the forwarded data.",
	}
	errs := &Family{
		Name: "otel_swissknife_processor_errors_total", Counter: true,
		Help: "Statement or condition errors of a transform or filter step.",
	}
	for _, st := range p.Processors().Status() {
		l := []string{"processor", st.Name, "type", st.Type, "signal", st.Signal}
		items.add(float64(st.Items), l...)
		dropped.add(float64(st.Dropped), l...)
		errs.add(float64(st.Errors), l...)
	}
	return []*Family{items, dropped, errs}
}

// totals are the totals of the detectors of one signal.
type totals struct {
	pii, limits, checks map[string]uint64
	ahead, late, dups   uint64
}

// totalsOf sums the totals of the sets.
func totalsOf(sets []*pipeline.Detectors, sig model.Signal) totals {
	t := totals{pii: map[string]uint64{}, limits: map[string]uint64{}, checks: map[string]uint64{}}
	for _, d := range sets {
		for k, n := range d.PII.Totals(sig) {
			t.pii[k] += n
		}
		for k, n := range d.Checks.LimitCounts(sig) {
			t.limits[k] += n
		}
		for k, n := range d.Checks.CheckCounts(sig) {
			t.checks[k] += n
		}
		a, l := d.Clock.Totals(sig)
		t.ahead, t.late, t.dups = t.ahead+a, t.late+l, t.dups+d.Dups.Total(sig)
	}
	return t
}

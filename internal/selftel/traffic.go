package selftel

import (
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/arrow"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/sampling"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/transform"
)

// Traffic is what one process counts of the telemetry that it handles.
// Only a standalone process and Main export it: Main reads the traffic of
// each ingestor and analyzer from the shared storage
// (docs/self-metrics.md#pipeline-metrics-on-main).
type Traffic struct {
	// Instance is the ingestor or the analyzer, for the label instance_id;
	// empty in a standalone process: no label.
	Instance string
	// Start is the start of the counters; zero: the start of this process.
	Start time.Time
	// Signals, Destinations, Processors, Sampling and Arrow are of an
	// ingestor, Captures and Findings are of an analyzer.
	Signals      map[model.Signal]stats.Summary
	Destinations []forwarder.Status
	Processors   []transform.StepStatus
	Sampling     *sampling.Stats
	Arrow        *arrow.Report
	Captures     []capture.Traffic
	Findings     pipeline.Totals
}

// LocalTraffic is the traffic of this process.
func LocalTraffic(p *pipeline.Pipeline) Traffic {
	t := Traffic{
		Signals: map[model.Signal]stats.Summary{}, Destinations: p.Forward.List(),
		Processors: p.Processors().Status(), Sampling: &sampling.Stats{}, Arrow: new(arrow.ReportOf("")),
		Captures: p.Captures.Traffic(), Findings: p.Totals(),
	}
	for _, sig := range model.AllSignals {
		t.Signals[sig] = p.Stats.Get(sig).Summary()
	}
	if s := p.Sampler(); s != nil {
		*t.Sampling = s.Stats()
	}
	return t
}

// TrafficFamilies are the metrics of the traffic of each process, with
// one family for all processes.
func TrafficFamilies(ts []Traffic) []*Family {
	var out []*Family
	byName := map[string]*Family{}
	for _, t := range ts {
		for _, f := range t.families() {
			f.from(t)
			if g := byName[f.Name]; g != nil {
				g.Samples, g.Hists = append(g.Samples, f.Samples...), append(g.Hists, f.Hists...)
				continue
			}
			byName[f.Name] = f
			out = append(out, f)
		}
	}
	return out
}

// from adds the process of t to the samples.
func (f *Family) from(t Traffic) {
	if t.Instance == "" {
		return
	}
	for i := range f.Samples {
		s := &f.Samples[i]
		s.Labels, s.Start = append([]string{"instance_id", t.Instance}, s.Labels...), t.Start
	}
	for i := range f.Hists {
		h := &f.Hists[i]
		h.Labels, h.Start = append([]string{"instance_id", t.Instance}, h.Labels...), t.Start
	}
}

func (t Traffic) families() []*Family {
	var out []*Family
	if t.Signals != nil {
		out = append(out, receivedFamilies(t.Signals)...)
		out = append(out, destFamilies(t.Destinations)...)
		out = append(out, processorFamilies(t.Processors)...)
	}
	if t.Sampling != nil {
		out = append(out, samplingFamilies(*t.Sampling)...)
	}
	if t.Arrow != nil {
		out = append(out, arrowFamilies(*t.Arrow)...)
	}
	if t.Captures != nil {
		out = append(out, captureFamilies(t.Captures)...)
	}
	if t.Findings != nil {
		out = append(out, detectorFamilies(t.Findings)...)
	}
	return out
}

// receivedFamilies count the received and the refused requests.
func receivedFamilies(sums map[model.Signal]stats.Summary) []*Family {
	reqs := &Family{
		Name: "otel_swissknife_received_requests_total", Counter: true,
		Help: "Export requests received, by signal and transport.",
	}
	items := &Family{
		Name: "otel_swissknife_received_items_total", Counter: true,
		Help: "Spans, data points and log records received.",
	}
	bytes := &Family{
		Name: "otel_swissknife_received_bytes_total", Counter: true, Help: "Payload bytes received (uncompressed).",
	}
	errs := &Family{
		Name: "otel_swissknife_received_error_items_total", Counter: true,
		Help: "Received spans with status ERROR and logs with severity >= ERROR.",
	}
	rej := &Family{
		Name: "otel_swissknife_rejected_requests_total", Counter: true,
		Help: "Requests that the proxy refused, by signal and reason (decode, too_large, unauthenticated, ingest).",
	}
	for _, sig := range model.AllSignals {
		sum := sums[sig]
		keys := make([]string, 0, len(sum.ByTransport))
		for k := range sum.ByTransport {
			if !strings.HasSuffix(k, "(rejected)") {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		s := string(sig)
		for _, k := range keys {
			reqs.add(float64(sum.ByTransport[k]), "signal", s, "transport", k)
		}
		items.add(float64(sum.Items), "signal", s)
		bytes.add(float64(sum.Bytes), "signal", s)
		errs.add(float64(sum.ErrorItems), "signal", s)
		for _, reason := range stats.RejectReasons {
			rej.add(float64(sum.RejectedBy[reason]), "signal", s, "reason", reason)
		}
	}
	return []*Family{reqs, items, bytes, errs, rej}
}

// destFamilies are the counters, the health and the opt-in histograms of
// each destination.
func destFamilies(dests []forwarder.Status) []*Family {
	var out []*Family
	for _, d := range destMetrics {
		f := &Family{Name: d.name, Counter: d.counter, Help: d.help}
		for _, x := range dests {
			f.add(d.get(x), "destination", x.Config.Name, "protocol", x.Config.Protocol)
		}
		out = append(out, f)
	}
	return append(append(out, destHealthFamilies(dests)...), destHistograms(dests)...)
}

// captureFamilies count the matched and held items of each capture, and
// its feed rate.
func captureFamilies(caps []capture.Traffic) []*Family {
	matched := &Family{
		Name: "otel_swissknife_capture_matched_total", Counter: true, Help: "Items that matched a capture's filter.",
	}
	buffered := &Family{Name: "otel_swissknife_capture_buffered_items", Help: "Items currently held by a capture."}
	rate := &Family{
		Name: "otel_swissknife_capture_feed_rate",
		Help: "Items per second that a capture kept in the last 10 s (the item list asks for a filter above " +
			"ui.list_rate_limit).",
	}
	for _, c := range caps {
		l := []string{"capture", c.ID, "signal", string(c.Signal)}
		matched.add(float64(c.Matched), l...)
		buffered.add(float64(c.Buffered), l...)
		rate.add(c.Rate, l...)
	}
	return []*Family{matched, buffered, rate}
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

// arrowFamilies compare the Arrow and the OTLP bytes of the OTel Arrow
// receiver and destinations.
func arrowFamilies(rep arrow.Report) []*Family {
	batches := &Family{
		Name: "otel_swissknife_arrow_batches_total", Counter: true,
		Help: "OTel Arrow batches, by side (receiver or destination), destination and signal.",
	}
	bytes := &Family{
		Name: "otel_swissknife_arrow_bytes_total", Counter: true,
		Help: "Bytes of the OTel Arrow batches (encoding arrow), of the same data as OTLP protobuf (encoding otlp) " +
			"and as OTLP compressed with zstd (encoding otlp_zstd).",
	}
	for _, r := range rep.Rows {
		l := []string{"side", r.Side, "destination", r.Name, "signal", string(r.Signal)}
		batches.add(float64(r.Batches), l...)
		bytes.add(float64(r.ArrowBytes), append(l, "encoding", "arrow")...)
		bytes.add(float64(r.OTLPBytes), append(l, "encoding", "otlp")...)
		bytes.add(float64(r.OTLPZstdBytes), append(l, "encoding", "otlp_zstd")...)
	}
	open := &Family{Name: "otel_swissknife_arrow_streams", Help: "Open streams of the OTel Arrow receiver."}
	open.add(float64(rep.Streams.Open))
	refused := &Family{
		Name: "otel_swissknife_arrow_streams_refused_total", Counter: true,
		Help: "Streams that the OTel Arrow receiver refused because receivers.arrow.max_streams were open.",
	}
	refused.add(float64(rep.Streams.Refused))
	return []*Family{batches, bytes, open, refused}
}

// samplingFamilies are the counters of the head and tail sampler.
func samplingFamilies(st sampling.Stats) []*Family {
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
func processorFamilies(steps []transform.StepStatus) []*Family {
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
	for _, st := range steps {
		l := []string{"processor", st.Name, "type", st.Type, "signal", st.Signal}
		items.add(float64(st.Items), l...)
		dropped.add(float64(st.Dropped), l...)
		errs.add(float64(st.Errors), l...)
	}
	return []*Family{items, dropped, errs}
}

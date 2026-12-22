// Package selftel is the troubleshooter's own telemetry: its metrics (as
// Prometheus text or pushed over OTLP) and its logs (console, optionally
// also over OTLP).
package selftel

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"

	"github.com/eenchev/otel-swissknife/internal/history"
	"github.com/eenchev/otel-swissknife/internal/opamp"
	"github.com/eenchev/otel-swissknife/internal/opampclient"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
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
	Start  time.Time // as Sample.Start
	Bounds []float64
	Counts []uint64
	Sum    float64
	Count  uint64
}

// Sample is one labelled value.
type Sample struct {
	Labels []string // key, value, key, value...
	Value  float64
	// Start is the start of a counter that another process counts; zero:
	// the start of this process.
	Start time.Time
}

func (f *Family) add(v float64, labels ...string) {
	f.Samples = append(f.Samples, Sample{Labels: labels, Value: v})
}

// ProcessFamilies are the metrics of the health of this process, in every
// role.
func ProcessFamilies(p *pipeline.Pipeline, version, revision string) []*Family {
	dropped := &Family{
		Name: "otel_swissknife_inspection_dropped_total", Counter: true,
		Help: "Requests forwarded but not inspected because the inspection queue was full.",
	}
	dropped.add(float64(p.InspectionDropped()))
	ok, failed := p.Captures.SaveCounts()
	saves := &Family{
		Name: "otel_swissknife_capture_store_saves_total", Counter: true,
		Help: "Saves of a capture with persist: true to the capture store, by result (ok or error).",
	}
	saves.add(float64(ok), "result", "ok")
	saves.add(float64(failed), "result", "error")
	return append([]*Family{buildFamily(version, revision), dropped, saves}, runtimeFamilies()...)
}

func buildFamily(version, revision string) *Family {
	f := &Family{Name: "otel_swissknife_build_info", Help: "Build information."}
	f.add(1, "version", version, "revision", revision)
	return f
}

// OpAMPClientFamilies are the connection of the OpAMP client and the
// configs that the server sent (docs/opamp-client.md).
func OpAMPClientFamilies(s opampclient.Status, managed int) []*Family {
	const prefix = "otel_swissknife_opamp_client_"
	connected := &Family{Name: prefix + "connected", Help: "1 while the OpAMP client is connected to the server."}
	if s.Connected {
		connected.add(1)
	} else {
		connected.add(0)
	}
	fails := &Family{
		Name: prefix + "connection_failures_total", Counter: true, Help: "Failed connections to the OpAMP server.",
	}
	fails.add(float64(s.Failures))
	configs := &Family{
		Name: prefix + "configs_total", Counter: true, Help: "Configs of the OpAMP server, by result (applied or failed).",
	}
	configs.add(float64(s.Applied), "result", opampclient.StatusApplied)
	configs.add(float64(s.Failed), "result", opampclient.StatusFailed)
	sections := &Family{Name: prefix + "managed_sections", Help: "Sections of the config that the OpAMP server manages."}
	sections.add(float64(managed))
	return []*Family{connected, fails, configs, sections}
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

// resource describes this process in OTLP. p is nil in a standalone
// process.
func resource(version string, p *Process) *resourcepb.Resource {
	r := &resourcepb.Resource{Attributes: []*commonpb.KeyValue{
		strKV("service.name", "otel-swissknife"), strKV("service.version", version),
	}}
	if p != nil {
		r.Attributes = append(r.Attributes, strKV("service.instance.id", p.Instance),
			strKV("otel_swissknife.role", p.Role))
	}
	return r
}

// ToOTLP converts the families to an OTLP metrics request: counters become
// cumulative monotonic sums starting at start, gauges become gauges.
// Prometheus "_total" suffixes are dropped from names.
func ToOTLP(fams []*Family, start, now time.Time, version string, p *Process,
) *colmetricspb.ExportMetricsServiceRequest {
	ms := make([]*metricspb.Metric, 0, len(fams))
	for _, f := range fams {
		dps := make([]*metricspb.NumberDataPoint, 0, len(f.Samples))
		for _, s := range f.Samples {
			dp := &metricspb.NumberDataPoint{
				TimeUnixNano: uint64(now.UnixNano()),
				Value:        &metricspb.NumberDataPoint_AsDouble{AsDouble: s.Value},
			}
			if f.Counter {
				dp.StartTimeUnixNano = startNano(s.Start, start)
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
		Resource: resource(version, p),
		ScopeMetrics: []*metricspb.ScopeMetrics{{
			Scope:   &commonpb.InstrumentationScope{Name: "otel-swissknife", Version: version},
			Metrics: ms,
		}},
	}}}
}

// startNano is the start of a cumulative point: own, or the start of this
// process.
func startNano(own, process time.Time) uint64 {
	if own.IsZero() {
		own = process
	}
	return uint64(own.UnixNano())
}

func otlpHistogram(hs []HistSample, start, now time.Time) *metricspb.Histogram {
	cumulative := metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE
	out := &metricspb.Histogram{AggregationTemporality: cumulative}
	for _, h := range hs {
		dp := &metricspb.HistogramDataPoint{
			StartTimeUnixNano: startNano(h.Start, start), TimeUnixNano: uint64(now.UnixNano()),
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

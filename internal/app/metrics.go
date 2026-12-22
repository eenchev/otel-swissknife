package app

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipemap"
	"github.com/eenchev/otel-swissknife/internal/selftel"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// MetricsHandler serves the troubleshooter's own metrics in Prometheus
// format, only the groups that are on, behind GuardMetrics.
func (c *Core) MetricsHandler() http.Handler {
	if c.GuardMetrics == nil {
		return http.HandlerFunc(c.serveMetrics)
	}
	return c.GuardMetrics(http.HandlerFunc(c.serveMetrics))
}

func (c *Core) serveMetrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	selftel.WritePrometheus(w, c.SelfMetricFamilies()) //nolint:contextcheck // the cluster read has its own timeout
}

// SelfMetricFamilies are the self-metrics of the groups that are on, for
// /metrics and the OTLP export. A standalone process counts the telemetry
// itself; Main exports the counts of the ingestors and the analyzers, which
// export only their own health.
func (c *Core) SelfMetricFamilies() []*selftel.Family {
	all := selftel.ProcessFamilies(c.P, c.Version, c.Revision)
	all = append(all, selftel.RoleFamily(c.Role()))
	all = append(all, selftel.HistoryFamilies(c.History)...)
	switch c.Role() {
	case config.RoleStandalone:
		now := time.Now()
		all = append(all, selftel.TrafficFamilies([]selftel.Traffic{selftel.LocalTraffic(c.P)})...)
		all = append(all, selftel.ServicesFamily(c.P.Map.Report("", now).Flows, now))
		if c.SelfMetrics.Get().Enabled("cardinality") {
			all = append(all, selftel.CardinalityFamily(c.P.Checks.Report(model.Metrics).Issues, now))
		}
		all = append(all, selftel.OpAMPFamilies(c.OpAMP)...)
	case config.RoleMain:
		all = append(all, c.mainFamilies()...)
		if c.Election != nil {
			all = append(all, selftel.LeaderFamilies(c.Election())...)
		}
		all = append(all, selftel.OpAMPFamilies(c.OpAMP)...)
	case config.RoleIngestor:
		all = append(all, selftel.IngestFamilies(c.Writer)...)
	case config.RoleAnalyzer:
		all = append(all, selftel.AnalyzerFamilies(c.Analyzer)...)
		all = append(all, selftel.DeliveryFamilies(c.P.Captures.DeliveryStats())...)
	}
	if c.OpAMPClient != nil {
		all = append(all, selftel.OpAMPClientFamilies(c.OpAMPClient(), len(c.Managed()))...)
	}
	all = append(all, selftel.SettingsFamily(c.Settings)...)
	all = append(all, selftel.StorageFamilies()...)
	all = append(all, selftel.ControlFamilies()...)
	all = append(all, selftel.APIFamilies()...)
	return selftel.Filter(all, c.Role(), c.SelfMetrics.Get())
}

// mainFamilies are the gauges of the cluster and the metrics of the
// telemetry that the ingestors and the analyzers handle. They come from the
// views that the API also uses: a scrape reads the shared storage at most
// once per view interval.
func (c *Core) mainFamilies() []*selftel.Family {
	ctx, cancel := context.WithTimeout(context.Background(), clusterReadTimeout)
	defer cancel()
	var out []*selftel.Family
	now := time.Now()
	if c.Cluster != nil && c.SelfMetrics.Get().Enabled("cluster") {
		if snap, err := c.Cluster.Get(ctx, now); err != nil {
			slog.WarnContext(ctx, "self-metrics: read the cluster", "err", err)
		} else {
			out = selftel.ClusterFamilies(snap, now)
		}
	}
	if c.Live == nil {
		return out
	}
	out = append(out, selftel.FindingFamilies(c.Live.Snapshots(ctx), now)...)
	if c.SelfMetrics.Get().Enabled("cardinality") {
		out = append(out, selftel.CardinalityFamily(c.Live.Checks(ctx, model.Metrics).Issues, now))
	}
	lives, err := c.Live.Get(ctx, now)
	if err != nil {
		slog.WarnContext(ctx, "self-metrics: read the live records", "err", err)
		return out
	}
	ts := make([]selftel.Traffic, len(lives))
	var flows []pipemap.Flow
	for i := range lives {
		ts[i] = trafficOf(&lives[i])
		if m := lives[i].Map; m != nil {
			flows = append(flows, m.Flows.Flows...)
		}
	}
	return append(append(out, selftel.TrafficFamilies(ts)...), selftel.ServicesFamily(flows, now))
}

// trafficOf is the traffic in the live record of an ingestor or an
// analyzer. The counters have the values of the process, without the resets
// of Main: a counter of a self-metric goes down only with a new boot.
func trafficOf(l *cluster.Live) selftel.Traffic {
	t := selftel.Traffic{Instance: l.Instance, Start: l.Started, Arrow: l.Arrow, Captures: l.Captures, Findings: l.Totals}
	if l.Pipeline == nil { // an analyzer
		return t
	}
	t.Signals = make(map[model.Signal]stats.Summary, len(l.Signals))
	for sig, s := range l.Signals {
		t.Signals[sig] = s.Detail.Summary
	}
	t.Destinations = partOf[DestinationList](l, PartDestinations).Destinations
	t.Processors = partOf[ProcessorList](l, PartProcessors).Processors
	t.Sampling = partOf[Sampling](l, PartSampling).Stats
	return t
}

// partOf decodes one part of the pipeline of l; empty when l has none.
func partOf[T any](l *cluster.Live, part string) T {
	var v T
	if raw, ok := l.Pipeline[part]; ok {
		if err := json.Unmarshal(raw, &v); err != nil {
			slog.Warn("self-metrics: live record", "instance", l.Instance, "part", part, "err", err)
		}
	}
	return v
}

// clusterReadTimeout limits the read of the cluster view for a scrape.
const clusterReadTimeout = 10 * time.Second

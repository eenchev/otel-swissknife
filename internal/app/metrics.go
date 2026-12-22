package app

import (
	"context"
	"net/http"
	"time"

	"github.com/eenchev/otel-swissknife/internal/selftel"
)

// ServeMetrics serves the troubleshooter's own metrics in Prometheus format,
// only the groups that are on.
func (c *Core) ServeMetrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	selftel.WritePrometheus(w, c.SelfMetricFamilies()) //nolint:contextcheck // the cluster read has its own timeout
}

// SelfMetricFamilies are the self-metrics of the groups that are on, for
// /metrics and the OTLP export.
func (c *Core) SelfMetricFamilies() []*selftel.Family {
	all := append(selftel.Collect(c.P, c.Version, c.Revision), selftel.OpAMPFamilies(c.OpAMP)...)
	all = append(all, selftel.HistoryFamilies(c.History)...)
	all = append(all, selftel.IngestFamilies(c.Writer)...)
	all = append(all, selftel.AnalyzerFamilies(c.Analyzer)...)
	if c.Analyzer != nil {
		all = append(all, selftel.DeliveryFamilies(c.P.Captures.DeliveryStats())...)
	}
	all = append(all, selftel.RoleFamily(c.Role()))
	all = append(all, selftel.SettingsFamily(c.Settings)...)
	all = append(all, c.clusterFamilies()...)
	return selftel.Filter(all, c.SelfMetrics.Get())
}

// clusterFamilies are the cluster gauges of Main, from the view that the
// API also uses: a scrape reads the shared storage at most once per view
// interval.
func (c *Core) clusterFamilies() []*selftel.Family {
	if c.Cluster == nil || !c.SelfMetrics.Get().Enabled("cluster") {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), clusterReadTimeout)
	defer cancel()
	snap, err := c.Cluster.Get(ctx, time.Now())
	if err != nil {
		return nil
	}
	out := selftel.ClusterFamilies(snap, time.Now())
	if c.Live != nil {
		out = append(out, selftel.FindingFamilies(c.Live.Snapshots(ctx), time.Now())...)
	}
	return out
}

// clusterReadTimeout limits the read of the cluster view for a scrape.
const clusterReadTimeout = 10 * time.Second

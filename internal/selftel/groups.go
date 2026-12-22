package selftel

import (
	"slices"
	"strings"
	"sync/atomic"

	"github.com/eenchev/otel-swissknife/internal/config"
)

// Groups holds the self-metric groups that are on. The UI, the API and a
// config reload change them while the proxy runs.
type Groups struct {
	v atomic.Pointer[config.SelfMetrics]
}

// NewGroups starts with the groups of the config.
func NewGroups(c config.SelfMetrics) *Groups {
	g := &Groups{}
	g.v.Store(&c)
	return g
}

// Get gives the settings; a nil Groups has the defaults.
func (g *Groups) Get() config.SelfMetrics {
	if g == nil {
		return config.SelfMetrics{}
	}
	return *g.v.Load()
}

// Set replaces the settings after a check.
func (g *Groups) Set(c config.SelfMetrics) error {
	if err := c.Validate(); err != nil {
		return err
	}
	g.v.Store(&c)
	return nil
}

// groupPrefixes give the group of a family by the start of its name; the
// first match wins. A family that matches none is in the core group.
var groupPrefixes = []struct{ prefix, group string }{
	{"go_", "runtime"},
	{"process_", "runtime"},
	{"otel_swissknife_received_", "received"},
	{"otel_swissknife_rejected_", "received"},
	{"otel_swissknife_destination_send_latency_seconds", "destination_histograms"},
	{"otel_swissknife_destination_payload_bytes", "destination_histograms"},
	{"otel_swissknife_destination_batch_items", "destination_histograms"},
	{"otel_swissknife_destination_", "destinations"},
	{"otel_swissknife_processor_", "transforms"},
	{"otel_swissknife_capture_store_", "persistence"},
	{"otel_swissknife_stats_history_", "persistence"},
	{"otel_swissknife_capture_", "captures"},
	{"otel_swissknife_sampling_", "sampling"},
	{"otel_swissknife_tail_sampling_", "sampling"},
	{"otel_swissknife_check_", "checks"},
	{"otel_swissknife_limit_", "limits"},
	{"otel_swissknife_cardinality_", "cardinality"},
	{"otel_swissknife_clock_skew_", "clock_skew"},
	{"otel_swissknife_pii_", "pii"},
	{"otel_swissknife_duplicate_", "duplicates"},
	{"otel_swissknife_active_services", "pipeline_map"},
	{"otel_swissknife_arrow_", "arrow"},
	{"otel_swissknife_ingest_", "ingest"},
	{"otel_swissknife_analyzer_", "analyzer"},
	{"otel_swissknife_cluster_", "cluster"},
	{"otel_swissknife_leader_", "leader_election"},
	{"otel_swissknife_shared_storage_", "shared_storage"},
	{"otel_swissknife_control_", "control_plane"},
	{"otel_swissknife_api_", "api"},
	{"otel_swissknife_opamp_client_", config.GroupOpAMPClient},
	{"otel_swissknife_opamp_", "opamp"},
}

// GroupOf gives the group of a metric family.
func GroupOf(name string) string {
	for _, p := range groupPrefixes {
		if strings.HasPrefix(name, p.prefix) {
			return p.group
		}
	}
	return config.GroupCore
}

// Filter keeps the families of the groups that role has and that are on.
func Filter(fams []*Family, role string, c config.SelfMetrics) []*Family {
	on, has := c.Resolved(), config.GroupsOf(role)
	out := fams[:0:0]
	for _, f := range fams {
		if g := GroupOf(f.Name); on[g] && slices.Contains(has, g) {
			out = append(out, f)
		}
	}
	return out
}

package config

import (
	"fmt"
	"maps"
	"slices"
)

// SelfMetrics switches groups of the self-metrics on and off, on /metrics
// and over OTLP alike. A group that is not set keeps its default.
type SelfMetrics struct {
	Groups map[string]bool `yaml:"groups,omitempty" json:"groups,omitempty"`
}

// MetricGroup is one group of self-metric families.
type MetricGroup struct {
	Name    string `json:"name"`
	Default bool   `json:"default"`
	// Always means the group cannot be switched off.
	Always bool   `json:"always,omitempty"`
	Help   string `json:"help"`
	// Roles are the roles that have the group.
	Roles []string `json:"-"`
}

// GroupCore is the group that is always on.
const GroupCore = "core"

// The roles lists of the groups (MetricGroup.Roles).
var (
	every       = []string{RoleStandalone, RoleMain, RoleIngestor, RoleAnalyzer}
	forwarding  = []string{RoleStandalone, RoleIngestor} // the received and forwarded traffic
	inspection  = []string{RoleStandalone, RoleAnalyzer} // the detectors and checks of the items
	captureRole = []string{RoleStandalone, RoleMain, RoleAnalyzer}
)

// MetricGroups are all groups, in the order of the dashboard rows.
var MetricGroups = []MetricGroup{
	{GroupCore, true, true, "Build info, role, received requests, items, bytes and error items, rejected requests " +
		"by reason, requests not inspected.", every},
	{"runtime", true, false, "Go runtime and process: goroutines, memory, GC cycles, CPU, start time.", every},
	{"destinations", true, false, "Sent, failed and dropped requests and items, retries, queue, latency, " +
		"batches, health and injected faults of each destination.", forwarding},
	{"destination_histograms", false, false, "Latency, payload and batch histograms of each destination. " +
		"Turns the histograms on at once.", forwarding},
	{"transforms", true, false, "Items, dropped items and errors of each transform and filter step.", forwarding},
	{"captures", true, false, "Matched and buffered items of each capture.", captureRole},
	{"sampling", true, false, "Spans and traces that the head and tail samplers kept or dropped.", forwarding},
	{"checks", true, false, "Schema and semantic-convention problems, by signal, rule and level.", inspection},
	{"limits", true, false, "Items and requests over a backend limit.", inspection},
	{"clock_skew", true, false, "Items ahead of the proxy clock, or late.", inspection},
	{"pii", true, false, "Values that look like personal data or secrets.", inspection},
	{"duplicates", true, false, "Items received again in the duplicate window.", inspection},
	{"pipeline_map", true, false, "Services that sent items in the last minute.", inspection},
	{"arrow", true, false, "OTel Arrow bytes, batches and receiver streams.", forwarding},
	{"ingest", true, false, "Ingestor role: accepted and failed events by source protocol, durable write " +
		"waits, archive segments, retries, backpressure and source offset commits.", []string{RoleIngestor}},
	{"analyzer", true, false, "Analyzer role: handled, duplicate and bad events, processed, compacted and " +
		"expired segments, leases, lost leases, failed steps and processing lag.", []string{RoleAnalyzer}},
	{
		"cluster", true, false, "Main role: the processes by role and health, the heartbeat age, the archive " +
			"backlog (partitions, leases, pending events and bytes, oldest pending event) and the capture catalog sync.",
		[]string{RoleMain},
	},
	{"opamp", true, false, "OpAMP agents and messages.", []string{RoleStandalone, RoleMain}},
}

// GroupsOf are the self-metric groups that a role has, in the order of
// MetricGroups: the other groups have no series in that role. The
// dashboards (internal/dashgen) and the Settings page use them.
func GroupsOf(role string) []string {
	var out []string
	for _, g := range MetricGroups {
		if slices.Contains(g.Roles, role) {
			out = append(out, g.Name)
		}
	}
	return out
}

// Validate refuses an unknown group and core: false.
func (s SelfMetrics) Validate() error {
	for _, name := range slices.Sorted(maps.Keys(s.Groups)) {
		i := slices.IndexFunc(MetricGroups, func(g MetricGroup) bool { return g.Name == name })
		if i < 0 {
			return fmt.Errorf("self_metrics.groups: unknown group %q", name)
		}
		if MetricGroups[i].Always && !s.Groups[name] {
			return fmt.Errorf("self_metrics.groups: the %s group is always on", name)
		}
	}
	return nil
}

// Enabled tells if a group is on: its setting, else its default.
func (s SelfMetrics) Enabled(group string) bool {
	for _, g := range MetricGroups {
		if g.Name != group {
			continue
		}
		if v, ok := s.Groups[group]; ok && !g.Always {
			return v
		}
		return g.Default
	}
	return false
}

// Resolved gives every group with its value.
func (s SelfMetrics) Resolved() map[string]bool {
	out := make(map[string]bool, len(MetricGroups))
	for _, g := range MetricGroups {
		out[g.Name] = s.Enabled(g.Name)
	}
	return out
}

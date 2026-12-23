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

// GroupLeaderElection is the group of a Main with cluster.leader_election.
const GroupLeaderElection = "leader_election"

// GroupOpAMPClient is the group of a process with opamp.client.
const GroupOpAMPClient = "opamp_client"

// The roles lists of the groups (MetricGroup.Roles). In a distributed
// setup, the ingestors and the analyzers export only the metrics of their
// own health: Main exports the metrics of the telemetry that they handle.
var (
	every       = []string{RoleStandalone, RoleMain, RoleIngestor, RoleAnalyzer}
	traffic     = []string{RoleStandalone, RoleMain}
	distributed = []string{RoleMain, RoleIngestor, RoleAnalyzer}
)

// MetricGroups are all groups, in the order of the dashboard rows.
var MetricGroups = []MetricGroup{
	{GroupCore, true, true, "Build info, role and requests not inspected.", every},
	{"runtime", true, false, "Go runtime and process: goroutines, memory, GC cycles, CPU, start time.", every},
	{"received", true, false, "Received requests, items, bytes and error items, and rejected requests.", traffic},
	{"destinations", true, false, "Sent, failed and dropped requests and items, retries, queue, latency, " +
		"batches, health and injected faults of each destination.", traffic},
	{"destination_histograms", false, false, "Latency, payload and batch histograms of each destination. " +
		"Turns the histograms on at once.", traffic},
	{"transforms", true, false, "Items, dropped items and errors of each transform and filter step.", traffic},
	{"captures", true, false, "Matched and buffered items and the feed rate of each capture.", traffic},
	{"sampling", true, false, "Spans and traces that the head and tail samplers kept or dropped.", traffic},
	{"checks", true, false, "Schema and semantic-convention problems, by signal, rule and level.", traffic},
	{"limits", true, false, "Items and requests over a backend limit.", traffic},
	{"cardinality", false, false, "Metrics and attributes over a cardinality limit, with their names.", traffic},
	{"clock_skew", true, false, "Items ahead of the proxy clock, or late.", traffic},
	{"pii", true, false, "Values that look like personal data or secrets.", traffic},
	{"duplicates", true, false, "Items received again in the duplicate window.", traffic},
	{"pipeline_map", true, false, "Services that sent items in the last minute.", traffic},
	{"arrow", true, false, "OTel Arrow bytes, batches and receiver streams.", traffic},
	{
		"persistence", true, false, "Saves to the capture store, and the rows and the size of the stats history.",
		[]string{RoleStandalone, RoleIngestor, RoleAnalyzer},
	},
	{"ingest", true, false, "Ingestor role: accepted and failed events by source protocol, durable write " +
		"waits, archive segments, retries, backpressure and source offset commits.", []string{RoleIngestor}},
	{"analyzer", true, false, "Analyzer role: handled, duplicate and bad events, processed, compacted and " +
		"expired segments, leases, lost leases, failed steps and processing lag.", []string{RoleAnalyzer}},
	{
		"cluster", true, false, "Main role: the processes by role and health, the heartbeat age, the archive " +
			"backlog (partitions, leases, pending events and bytes, oldest pending event) and the capture catalog sync.",
		[]string{RoleMain},
	},
	{GroupLeaderElection, true, false, "Main role with cluster.leader_election: if the replica leads, the leader epoch, " +
		"the lease age, new leaders and lease errors. Also on a standby.", []string{RoleMain}},
	{"shared_storage", false, false, "Distributed roles: the requests to the shared storage by operation and " +
		"result, their duration, the bytes and the requests in flight.", distributed},
	{"control_plane", false, false, "Distributed roles: the periodic tasks, the commands of Main, the preflight " +
		"checks and the published settings.", distributed},
	{"api", false, false, "Requests to the HTTP API by area, method and status code, and their duration.", traffic},
	{"opamp", true, false, "OpAMP agents and messages.", traffic},
	{GroupOpAMPClient, false, false, "Connection of the OpAMP client, and the configs of the OpAMP server.", traffic},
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
			return fmt.Errorf("telemetry.metrics.groups: unknown group %q", name)
		}
		if MetricGroups[i].Always && !s.Groups[name] {
			return fmt.Errorf("telemetry.metrics.groups: the %s group is always on", name)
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

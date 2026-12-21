package selftel

import (
	"time"

	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/findstore"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

// clusterRoles and clusterHealths are the label values of the cluster
// gauges: a fixed set, so that each series exists also at zero.
var (
	clusterRoles   = []string{"main", "ingestor", "analyzer"}
	clusterHealths = []registry.Health{registry.HealthUp, registry.HealthStale, registry.HealthOffline}
)

// ClusterFamilies are the gauges of Main's view of the cluster
// (docs/cluster.md): the processes by role and health, the heartbeat age,
// the archive backlog and the capture catalog sync. nil outside Main.
// The labels have fixed values only: no instance ids.
func ClusterFamilies(s *cluster.Snapshot, now time.Time) []*Family {
	if s == nil {
		return nil
	}
	inst := &Family{Name: "otel_swissknife_cluster_instances", Help: "Current boots of the processes, by role and health."}
	age := &Family{
		Name: "otel_swissknife_cluster_heartbeat_age_seconds",
		Help: "Age of the oldest heartbeat of the running processes (up or stale), by role.",
	}
	count, oldest, mainRev := countInstances(s.Instances, now)
	for _, r := range clusterRoles {
		for _, h := range clusterHealths {
			inst.add(float64(count[r][h]), "role", r, "health", string(h))
		}
		age.add(oldest[r], "role", r)
	}
	behind := 0
	for _, in := range s.Instances {
		if !in.Older && in.Health == registry.HealthUp && in.Details != nil && in.Details.Analyzer != nil &&
			in.Details.Analyzer.DefinitionsRevision < mainRev {
			behind++
		}
	}
	return append([]*Family{inst, age}, backlogFamilies(s, now, behind)...)
}

func backlogFamilies(s *cluster.Snapshot, now time.Time, behind int) []*Family {
	var leased, events int
	var bytes int64
	var first time.Time
	for _, p := range s.Partitions {
		if p.Leased {
			leased++
		}
		events += p.PendingEvents
		for _, b := range p.Streams {
			bytes += b.Bytes
			if !b.Oldest.IsZero() && (first.IsZero() || b.Oldest.Before(first)) {
				first = b.Oldest
			}
		}
	}
	oldest := 0.0
	if !first.IsZero() {
		oldest = max(now.Sub(first).Seconds(), 0)
	}
	gauges := []struct {
		name, help string
		v          float64
	}{
		{"otel_swissknife_cluster_partitions", "Partitions of the ingress archive.", float64(len(s.Partitions))},
		{"otel_swissknife_cluster_leased_partitions", "Partitions with a valid analyzer lease.", float64(leased)},
		{"otel_swissknife_cluster_pending_events", "Archived events that no analyzer checkpointed yet.", float64(events)},
		{"otel_swissknife_cluster_pending_bytes", "Bytes of the pending archive segments.", float64(bytes)},
		{
			"otel_swissknife_cluster_oldest_pending_seconds",
			"Age of the oldest pending event in the archive; 0 without backlog.", oldest,
		},
		{
			"otel_swissknife_cluster_analyzers_behind_catalog",
			"Running analyzers that did not apply the last capture catalog of Main yet.", float64(behind),
		},
		{
			"otel_swissknife_cluster_read_errors", "Errors of the last read of the registry and the archive.",
			float64(len(s.Errors)),
		},
	}
	out := make([]*Family, 0, len(gauges))
	for _, g := range gauges {
		f := &Family{Name: g.name, Help: g.help}
		f.add(g.v)
		out = append(out, f)
	}
	return out
}

// countInstances counts the current boots by role and health, and gives
// the oldest heartbeat age of the running boots of each role and the last
// catalog revision of Main.
func countInstances(ins []cluster.Instance, now time.Time) (
	count map[string]map[registry.Health]int, oldest map[string]float64, mainRev uint64,
) {
	count, oldest = map[string]map[registry.Health]int{}, map[string]float64{}
	for _, in := range ins {
		if in.Older {
			continue
		}
		if count[in.Role] == nil {
			count[in.Role] = map[registry.Health]int{}
		}
		count[in.Role][in.Health]++
		if in.Health == registry.HealthOffline {
			continue
		}
		oldest[in.Role] = max(oldest[in.Role], now.Sub(in.Updated).Seconds())
		if in.Details != nil && in.Details.Main != nil {
			mainRev = max(mainRev, in.Details.Main.DefinitionsRevision)
		}
	}
	return count, oldest, mainRev
}

// findingStates are the label values of the findings gauge.
var findingStates = []string{
	findstore.StateOK, findstore.StateEmpty, findstore.StateStale, findstore.StateMissing, findstore.StateBad,
}

// FindingFamilies are the gauges of the committed findings that Main
// reads (docs/analyzer.md#on-main): the partitions by state and the age
// of the oldest snapshot that Main shows.
func FindingFamilies(parts []findstore.Partition, now time.Time) []*Family {
	if parts == nil {
		return nil
	}
	count := map[string]int{}
	var oldest float64
	for _, p := range parts {
		count[p.State]++
		if (p.State == findstore.StateOK || p.State == findstore.StateStale) && !p.Committed.IsZero() {
			oldest = max(oldest, now.Sub(p.Committed).Seconds())
		}
	}
	states := &Family{
		Name: "otel_swissknife_cluster_finding_partitions",
		Help: "Partitions by the state of their committed findings: ok, empty, stale, missing or bad.",
	}
	for _, s := range findingStates {
		states.add(float64(count[s]), "state", s)
	}
	age := &Family{
		Name: "otel_swissknife_cluster_findings_age_seconds",
		Help: "Age of the oldest committed findings snapshot that Main shows; 0 without one.",
	}
	age.add(oldest)
	return []*Family{states, age}
}

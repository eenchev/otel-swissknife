package selftel

import (
	"slices"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

func inst(role string, h registry.Health, updated time.Time, d *cluster.Details) cluster.Instance {
	return cluster.Instance{
		Entry:   registry.Entry{Status: registry.Status{Role: role, Updated: updated}, Health: h},
		Details: d,
	}
}

func value(t *testing.T, fams []*Family, name string, labels ...string) float64 {
	t.Helper()
	for _, f := range fams {
		if f.Name != name {
			continue
		}
		for _, s := range f.Samples {
			if slices.Equal(s.Labels, labels) {
				return s.Value
			}
		}
	}
	t.Fatalf("no sample %s %v", name, labels)
	return 0
}

func TestClusterFamilies(t *testing.T) {
	if ClusterFamilies(nil, time.Now()) != nil {
		t.Error("families without a snapshot")
	}
	now := time.Unix(1000, 0)
	older := inst("ingestor", registry.HealthOffline, now, nil)
	older.Older = true
	s := &cluster.Snapshot{
		Instances: []cluster.Instance{
			inst("main", registry.HealthUp, now.Add(-2*time.Second), &cluster.Details{Main: &cluster.MainDetails{DefinitionsRevision: 3}}),
			inst("ingestor", registry.HealthUp, now.Add(-time.Second), nil),
			inst("ingestor", registry.HealthStale, now.Add(-30*time.Second), nil),
			inst("ingestor", registry.HealthOffline, now.Add(-time.Hour), nil),
			older,
			inst("analyzer", registry.HealthUp, now, &cluster.Details{Analyzer: &cluster.AnalyzerDetails{DefinitionsRevision: 2}}),
			inst("analyzer", registry.HealthUp, now, &cluster.Details{Analyzer: &cluster.AnalyzerDetails{DefinitionsRevision: 3}}),
		},
		Partitions: []cluster.Partition{
			{Partition: 0, Leased: true, PendingEvents: 5, Streams: []archive.Backlog{
				{Bytes: 100, Oldest: now.Add(-time.Minute)}, {Bytes: 20},
			}},
			{Partition: 1, PendingEvents: 1, Streams: []archive.Backlog{{Bytes: 7, Oldest: now.Add(-10 * time.Second)}}},
		},
		Errors: []string{"x"},
	}
	f := ClusterFamilies(s, now)
	checks := []struct {
		name   string
		labels []string
		want   float64
	}{
		{"otel_swissknife_cluster_instances", []string{"role", "ingestor", "health", "up"}, 1},
		{"otel_swissknife_cluster_instances", []string{"role", "ingestor", "health", "stale"}, 1},
		{"otel_swissknife_cluster_instances", []string{"role", "ingestor", "health", "offline"}, 1},
		{"otel_swissknife_cluster_instances", []string{"role", "analyzer", "health", "stale"}, 0},
		{"otel_swissknife_cluster_heartbeat_age_seconds", []string{"role", "ingestor"}, 30},
		{"otel_swissknife_cluster_heartbeat_age_seconds", []string{"role", "main"}, 2},
		{"otel_swissknife_cluster_partitions", nil, 2},
		{"otel_swissknife_cluster_leased_partitions", nil, 1},
		{"otel_swissknife_cluster_pending_events", nil, 6},
		{"otel_swissknife_cluster_pending_bytes", nil, 127},
		{"otel_swissknife_cluster_oldest_pending_seconds", nil, 60},
		{"otel_swissknife_cluster_analyzers_behind_catalog", nil, 1},
		{"otel_swissknife_cluster_read_errors", nil, 1},
	}
	for _, c := range checks {
		if got := value(t, f, c.name, c.labels...); got != c.want {
			t.Errorf("%s %v = %v, want %v", c.name, c.labels, got, c.want)
		}
	}
	empty := ClusterFamilies(&cluster.Snapshot{}, now)
	if got := value(t, empty, "otel_swissknife_cluster_oldest_pending_seconds"); got != 0 {
		t.Errorf("oldest pending without backlog = %v", got)
	}
	for _, fam := range f {
		if GroupOf(fam.Name) != "cluster" {
			t.Errorf("%s in group %s", fam.Name, GroupOf(fam.Name))
		}
	}
}

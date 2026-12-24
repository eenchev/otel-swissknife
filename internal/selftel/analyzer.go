package selftel

import (
	"github.com/eenchev/otel-swissknife/internal/analyzer"
	"github.com/eenchev/otel-swissknife/internal/capture"
)

// AnalyzerFamilies are the counters of an analyzer (docs/analyzer.md);
// nil in the other roles.
func AnalyzerFamilies(s *analyzer.Stats) []*Family {
	if s == nil {
		return nil
	}
	counters := []struct {
		name, help string
		v          uint64
	}{
		{"otel_swissknife_analyzer_events_total", "Events that the analyzer inspected and captured.", s.Events.Load()},
		{
			"otel_swissknife_analyzer_duplicate_events_total",
			"Events dropped because the dedup window had their id.", s.Duplicates.Load(),
		},
		{
			"otel_swissknife_analyzer_bad_events_total",
			"Events that the analyzer could not decode or resolve, skipped.", s.Failed.Load(),
		},
		{"otel_swissknife_analyzer_segments_total", "Archive segments processed.", s.Segments.Load()},
		{"otel_swissknife_analyzer_errors_total", "Failed steps; the analyzer tries them again.", s.Errors.Load()},
		{
			"otel_swissknife_analyzer_leases_lost_total", "Partition leases that expired or another analyzer took.",
			s.LeasesLost.Load(),
		},
		{"otel_swissknife_analyzer_compacted_segments_total", "Segments merged by the compaction.", s.Compacted.Load()},
		{
			"otel_swissknife_analyzer_expired_segments_total", "Segments removed by the archive retention.",
			s.Expired.Load(),
		},
		{
			"otel_swissknife_analyzer_findings_commits_total",
			"Findings snapshots of the partitions that the analyzer committed.", s.Commits.Load(),
		},
		{
			"otel_swissknife_analyzer_duplicate_window_resets_total",
			"Partition claims: each one starts the duplicate window of the partition empty.", s.Claims.Load(),
		},
		{
			"otel_swissknife_analyzer_findings_lost_total",
			"Losses of committed findings: a snapshot or a commit record was gone or damaged.", s.Lost.Load(),
		},
		{
			"otel_swissknife_analyzer_replayed_segments_total",
			"Segments processed again after a restart or a takeover that the committed findings had already.",
			s.Replayed.Load(),
		},
		{
			"otel_swissknife_analyzer_archived_segments_total",
			"Archive segments that the analyzer wrote from the Kafka log.", s.Archived.Load(),
		},
		{
			"otel_swissknife_analyzer_missed_records_total",
			"Records that Kafka removed before an analyzer processed them: accepted data that is lost.", s.Missed.Load(),
		},
	}
	out := make([]*Family, 0, len(counters)+2)
	for _, c := range counters {
		f := &Family{Name: c.name, Counter: true, Help: c.help}
		f.add(float64(c.v))
		out = append(out, f)
	}
	leases := &Family{Name: "otel_swissknife_analyzer_leases", Help: "Partition leases that the analyzer holds."}
	leases.add(float64(s.Leases.Load()))
	lag := &Family{
		Name: "otel_swissknife_analyzer_lag_seconds",
		Help: "Age of the oldest event in the last processing step; 0 when nothing waited.",
	}
	lag.add(float64(s.Lag.Load()))
	return append(out, leases, lag)
}

// DeliveryFamilies count the delivery results that an analyzer got
// (docs/ingest.md#delivery-results). waiting is the events with captured
// items that wait for theirs.
func DeliveryFamilies(st *capture.DeliveryStats, waiting int) []*Family {
	res := &Family{
		Name: "otel_swissknife_analyzer_delivery_results_total", Counter: true,
		Help: "Delivery results from the ingestors: joined with captured items, saved for the analyzer that " +
			"captured the items (orphan), or lost because too many events waited.",
	}
	res.add(float64(st.Joined.Load()), "result", "joined")
	res.add(float64(st.Orphans.Load()), "result", "orphan")
	res.add(float64(st.Lost.Load()), "result", "lost")
	wait := &Family{
		Name: "otel_swissknife_analyzer_delivery_waiting_events",
		Help: "Events with captured items that wait for their delivery result.",
	}
	wait.add(float64(waiting))
	return []*Family{res, wait}
}

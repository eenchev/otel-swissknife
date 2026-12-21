package selftel

import "github.com/eenchev/otel-swissknife/internal/analyzer"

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

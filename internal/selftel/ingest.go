package selftel

import (
	"maps"
	"slices"

	"github.com/eenchev/otel-swissknife/internal/ingest"
)

// ingestFamilies are the counters of the distributed ingestion role
// (docs/ingest.md). In the standalone role they stay at zero.
func ingestFamilies() []*Family {
	s := ingest.Stats.Status()
	var out []*Family
	fam := func(name string, counter bool, help string) *Family {
		f := &Family{Name: name, Counter: counter, Help: help}
		out = append(out, f)
		return f
	}
	fam("otel_swissknife_ingest_role", false, "The ingest role of the process: 1 for the role it has.").
		add(1, "role", s.Role)
	pub := fam("otel_swissknife_ingest_published_events_total", true,
		"Events that crossed the durable ingestion boundary (the broker acknowledged them), by source protocol.")
	fail := fam("otel_swissknife_ingest_publish_failures_total", true,
		"Events that did not cross the boundary, by source protocol. For jaeger_udp each one is a lost datagram.")
	for _, p := range slices.Sorted(maps.Keys(s.ByProtocol)) {
		pub.add(float64(s.ByProtocol[p].Published), "protocol", p)
		fail.add(float64(s.ByProtocol[p].Failed), "protocol", p)
	}
	counters := []struct {
		name, help string
		v          uint64
	}{
		{"otel_swissknife_ingest_published_bytes_total", "Bytes of the published events.", s.PublishedBytes},
		{
			"otel_swissknife_ingest_too_large_total",
			"Requests refused because their event is over ingest.max_event_size.",
			s.TooLarge,
		},
		{
			"otel_swissknife_ingest_offloaded_payloads_total",
			"Payloads written to the payload store because the event was too large.",
			s.Offloaded,
		},
		{"otel_swissknife_ingest_consumed_events_total", "Events that the worker handled.", s.Consumed},
		{
			"otel_swissknife_ingest_duplicate_events_total",
			"Events that the worker dropped because it saw their id before.",
			s.Duplicates,
		},
		{
			"otel_swissknife_ingest_invalid_events_total",
			"Records of the internal topics that are not events of this version.",
			s.Invalid,
		},
		{
			"otel_swissknife_ingest_handle_failures_total",
			"Events that the worker could not inspect (canonical data or payload).",
			s.HandleFailed,
		},
		{"otel_swissknife_ingest_commit_failures_total", "Offset commits of the worker that failed.", s.CommitFailed},
		{"otel_swissknife_ingest_archived_objects_total", "Objects that the worker wrote to the archive.", s.Archived},
		{"otel_swissknife_ingest_archived_bytes_total", "Bytes that the worker wrote to the archive.", s.ArchivedBytes},
		{
			"otel_swissknife_ingest_archive_failures_total",
			"Archive writes that failed (the worker tries again).",
			s.ArchiveFailed,
		},
	}
	for _, c := range counters {
		fam(c.name, true, c.help).add(float64(c.v))
	}
	commits := fam("otel_swissknife_ingest_commits_total", true,
		"Offset commits: stream internal (the worker) or source (the Kafka receiver of an ingestor).")
	commits.add(float64(s.Commits), "stream", "internal")
	commits.add(float64(s.SourceCommits), "stream", "source")
	fam("otel_swissknife_ingest_publish_seconds_total", true, "Time spent waiting for broker acknowledgements.").
		add(s.PublishSeconds)
	weak := 0
	for _, t := range s.Topics {
		if t.Weak {
			weak++
		}
	}
	fam("otel_swissknife_ingest_weak_topics", false,
		"Internal topics with replication under 3 or min.insync.replicas under 2.").add(float64(weak))
	return out
}

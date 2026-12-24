package selftel

import (
	"maps"
	"slices"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/ingest"
)

// RoleFamily is the role of the process (role): 1 for its role.
func RoleFamily(role string) *Family {
	f := &Family{Name: "otel_swissknife_role", Help: "The runtime role of the process: 1 for the role it has."}
	f.add(1, "role", role)
	return f
}

// IngestFamilies are the counters of the ingestion boundary and the
// archive writer of an ingestor (docs/ingest.md); nil without a writer.
func IngestFamilies(w *archive.WriterStats) []*Family {
	if w == nil {
		return nil
	}
	var out []*Family
	fam := func(name string, counter bool, help string) *Family {
		f := &Family{Name: name, Counter: counter, Help: help}
		out = append(out, f)
		return f
	}
	byProto := ingest.Stats.ByProtocol()
	acc := fam("otel_swissknife_ingest_accepted_events_total", true,
		"Events that crossed the durable ingestion boundary (committed in the shared storage), by source protocol.")
	fail := fam("otel_swissknife_ingest_failures_total", true,
		"Events that did not cross the boundary, by source protocol. For jaeger_udp each one is a lost datagram.")
	for _, p := range slices.Sorted(maps.Keys(byProto)) {
		acc.add(float64(byProto[p].Accepted), "protocol", p)
		fail.add(float64(byProto[p].Failed), "protocol", p)
	}
	s := ingest.Stats
	counters := []struct {
		name, help string
		v          uint64
	}{
		{"otel_swissknife_ingest_too_large_total", "Requests refused because their event is too large.", s.TooLarge.Load()},
		{
			"otel_swissknife_ingest_offloaded_payloads_total",
			"Payloads written to payload objects because the event was over ingest.max_event_size.",
			s.Offloaded.Load(),
		},
		{
			"otel_swissknife_ingest_source_commits_total",
			"Offset commits of the Kafka receiver, after the records were written.",
			s.SourceCommits.Load(),
		},
		{"otel_swissknife_ingest_archive_events_total", "Events in committed segments.", w.Events.Load()},
		{"otel_swissknife_ingest_archive_segments_total", "Committed segments.", w.Segments.Load()},
		{"otel_swissknife_ingest_archive_bytes_total", "Stored bytes of the committed segments.", w.Bytes.Load()},
		{
			"otel_swissknife_ingest_archive_raw_bytes_total",
			"Bytes of the committed segments before compression.",
			w.RawBytes.Load(),
		},
		{"otel_swissknife_ingest_archive_retries_total", "Storage writes that were tried again.", w.Retries.Load()},
		{
			"otel_swissknife_ingest_archive_backpressure_total",
			"Events refused because ingest.max_pending bytes wait for their write.",
			w.Backpressure.Load(),
		},
		{
			"otel_swissknife_ingest_archive_failures_total",
			"Events of segments that the writer could not commit (the clients got a retryable error).",
			w.Failed.Load(),
		},
	}
	for _, c := range counters {
		fam(c.name, true, c.help).add(float64(c.v))
	}
	res := fam("otel_swissknife_ingest_delivery_results_total", true,
		"Delivery results (the answers of the destinations) written for the analyzers, or dropped.")
	res.add(float64(s.DeliveriesWritten.Load()), "result", "written")
	res.add(float64(s.DeliveriesDropped.Load()), "result", "dropped")
	fam("otel_swissknife_ingest_wait_seconds_total", true, "Time spent waiting for durable writes.").
		add(float64(s.WaitNanos.Load()) / 1e9)
	fam("otel_swissknife_ingest_archive_pending_bytes", false, "Bytes that wait for their write.").
		add(float64(w.Pending.Load()))
	return append(out, durations("otel_swissknife_ingest_archive_stage_duration_seconds",
		"Time of a segment in each part of its write: fill (open for events), encode (compression), upload (the data), "+
			"order (wait for the segments before it) and manifest (the commit marker). With a Kafka log, the only part is "+
			"kafka (the commit of one event).", w.Stages.Points(), "stage"))
}

// SettingsFamily tells the revision of the settings from Main that an
// ingestor or an analyzer runs (docs/cluster.md#revisions); nil without
// an applier.
func SettingsFamily(a *cluster.Applier) []*Family {
	if a == nil {
		return nil
	}
	f := &Family{
		Name: "otel_swissknife_settings_revision_info",
		Help: "The revision of the settings from Main that the process runs; none: only the config file.",
	}
	f.add(1, "revision", a.State().Revision)
	return []*Family{f}
}

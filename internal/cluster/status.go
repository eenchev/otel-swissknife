// Package cluster is the status of a distributed setup (docs/cluster.md).
// Each ingestor, analyzer and Main process publishes its status to the
// registry in the shared storage. Main reads the registry, the leases and
// the backlog of the archive, and serves them in its API and UI. Main
// never calls the HTTP endpoints of the other processes.
//
// The details hold no secrets: no credentials, tokens, headers, endpoint
// URLs or telemetry payloads.
package cluster

import (
	"maps"
	"slices"
	"time"

	"github.com/eenchev/otel-swissknife/internal/analyzer"
	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/receiver"
)

// Details is the role-specific part of a status snapshot. Only the
// part of the role is set.
type Details struct {
	Main     *MainDetails     `json:"main,omitempty"`
	Ingestor *IngestorDetails `json:"ingestor,omitempty"`
	Analyzer *AnalyzerDetails `json:"analyzer,omitempty"`
}

// MainDetails is what Main publishes.
type MainDetails struct {
	// DefinitionsRevision is the revision of the capture catalog that
	// Main wrote last.
	DefinitionsRevision uint64 `json:"definitions_revision"`
	Captures            int    `json:"captures"`
	// Standby is set on a replica of Main that waits to lead: it serves no
	// UI and no API (docs/high-availability.md).
	Standby bool `json:"standby,omitempty"`
	// LeaderEpoch is set on the leader when leader_election is on. Each new
	// leader has a higher one: after a crash, the snapshot of the dead
	// leader stays for some time, and the highest epoch is the leader.
	LeaderEpoch uint64 `json:"leader_epoch,omitempty"`
}

// IngestorDetails is what an ingestor publishes.
type IngestorDetails struct {
	Receivers    []Receiver               `json:"receivers"`
	Protocols    map[string]ProtocolCount `json:"protocols"`
	Destinations []Destination            `json:"destinations"`
	Writer       Writer                   `json:"writer"`
	// Progress is the backlog of the ingestor in each partition. Main takes
	// it out: the partitions show it. nil: an older version.
	Progress *[]archive.Progress `json:"progress,omitempty"`
	// Desired are the versions of the desired settings that the ingestor
	// applied (docs/cluster.md#settings-from-main).
	Desired *DesiredState `json:"desired,omitempty"`
	// SettingsDisabled is cluster.settings.enabled: false: the process
	// uses only its config file.
	SettingsDisabled bool `json:"settings_disabled,omitempty"`
	// CommandsDisabled is cluster.commands.enabled: false: the ingestor
	// runs no commands of Main.
	CommandsDisabled bool `json:"commands_disabled,omitempty"`
}

// Receiver is the state of one receiver, without its settings.
type Receiver struct {
	Kind    string `json:"kind"`
	Running bool   `json:"running"`
	Address string `json:"address,omitempty"`
	TLS     bool   `json:"tls"`
}

// ProtocolCount counts the events of one source protocol.
type ProtocolCount struct {
	Accepted uint64 `json:"accepted"`
	Failed   uint64 `json:"failed"`
}

// Destination is the state of one destination: its name, never its
// endpoint or headers.
type Destination struct {
	Name           string `json:"name"`
	Health         string `json:"health"`
	Primary        bool   `json:"primary,omitempty"`
	SentRequests   uint64 `json:"sent_requests"`
	FailedRequests uint64 `json:"failed_requests"`
	QueueDepth     int    `json:"queue_depth"`
}

// Writer is the state of the archive writer of an ingestor.
type Writer struct {
	Events       uint64 `json:"events"`
	Segments     uint64 `json:"segments"`
	Bytes        uint64 `json:"bytes"`
	Failed       uint64 `json:"failed_events"`
	Retries      uint64 `json:"retries"`
	Backpressure uint64 `json:"backpressure"`
	PendingBytes int64  `json:"pending_bytes"`
}

// AnalyzerDetails is what an analyzer publishes.
type AnalyzerDetails struct {
	Leases     []Lease `json:"leases"`
	Events     uint64  `json:"events"`
	Duplicates uint64  `json:"duplicates"`
	Bad        uint64  `json:"bad_events"`
	// RecentBad is the last bad events, newest first, without payloads.
	RecentBad  []analyzer.BadEvent `json:"recent_bad,omitempty"`
	Segments   uint64              `json:"segments"`
	Errors     uint64              `json:"errors"`
	LeasesLost uint64              `json:"leases_lost"`
	Compacted  uint64              `json:"compacted_segments"`
	Expired    uint64              `json:"expired_segments"`
	LagSeconds int64               `json:"lag_seconds"`
	// Commits, Claims and Replayed are the counters of the durable
	// findings (docs/analyzer.md#durable-findings).
	Commits  uint64 `json:"findings_commits"`
	Lost     uint64 `json:"findings_lost"`
	Claims   uint64 `json:"duplicate_window_resets"`
	Replayed uint64 `json:"replayed_segments"`
	// Archived are the segments that the analyzer wrote from the Kafka log,
	// and Missed the records that Kafka removed before an analyzer processed
	// them (docs/kafka-log.md).
	Archived uint64 `json:"archived_segments,omitempty"`
	Missed   uint64 `json:"missed_records,omitempty"`
	// DefinitionsRevision is the revision of the capture catalog that the
	// analyzer applied; behind Main's while it syncs.
	DefinitionsRevision uint64 `json:"definitions_revision"`
	Captures            int    `json:"captures"`
	// DefinitionsError is the last error of the sync, if any.
	DefinitionsError string `json:"definitions_error,omitempty"`
	// Desired are the versions of the desired settings that the analyzer
	// applied.
	Desired *DesiredState `json:"desired,omitempty"`
	// SettingsDisabled is cluster.settings.enabled: false: the process
	// uses only its config file.
	SettingsDisabled bool `json:"settings_disabled,omitempty"`
	// CommandsDisabled is cluster.commands.enabled: false.
	CommandsDisabled bool `json:"commands_disabled,omitempty"`
}

// Lease is a partition lease that an analyzer holds.
type Lease struct {
	Partition int       `json:"partition"`
	Epoch     uint64    `json:"epoch"`
	Expires   time.Time `json:"expires"`
}

// IngestorOf builds the details of an ingestor.
func IngestorOf(recv []receiver.Status, dests []forwarder.Status, w *archive.WriterStats) *IngestorDetails {
	d := &IngestorDetails{Protocols: map[string]ProtocolCount{}, Receivers: []Receiver{}, Destinations: []Destination{}}
	for _, r := range recv {
		if r.Config.Listen == "" && r.Kafka == nil && !r.Running {
			continue
		}
		d.Receivers = append(d.Receivers, Receiver{
			Kind: r.Kind, Running: r.Running, Address: r.Address, TLS: r.Security.TLS,
		})
	}
	byProto := ingest.Stats.ByProtocol()
	for _, p := range slices.Sorted(maps.Keys(byProto)) {
		d.Protocols[p] = ProtocolCount{Accepted: byProto[p].Accepted, Failed: byProto[p].Failed}
	}
	for _, s := range dests {
		d.Destinations = append(d.Destinations, Destination{
			Name: s.Config.Name, Health: s.Health, Primary: s.Config.Primary, SentRequests: s.SentRequests,
			FailedRequests: s.FailedReqs, QueueDepth: s.QueueDepth,
		})
	}
	if w != nil {
		d.Writer = Writer{
			Events: w.Events.Load(), Segments: w.Segments.Load(), Bytes: w.Bytes.Load(), Failed: w.Failed.Load(),
			Retries: w.Retries.Load(), Backpressure: w.Backpressure.Load(), PendingBytes: w.Pending.Load(),
		}
	}
	return d
}

// AnalyzerOf builds the details of an analyzer.
func AnalyzerOf(a *analyzer.Analyzer) *AnalyzerDetails {
	s := &a.Stats
	d := &AnalyzerDetails{
		Leases: []Lease{}, Events: s.Events.Load(), Duplicates: s.Duplicates.Load(), Bad: s.Failed.Load(),
		Segments: s.Segments.Load(), Errors: s.Errors.Load(), LeasesLost: s.LeasesLost.Load(),
		Compacted: s.Compacted.Load(), Expired: s.Expired.Load(), LagSeconds: s.Lag.Load(),
		RecentBad: a.BadEvents(), Commits: s.Commits.Load(), Claims: s.Claims.Load(), Replayed: s.Replayed.Load(),
		Lost: s.Lost.Load(), Archived: s.Archived.Load(), Missed: s.Missed.Load(),
	}
	for _, l := range a.Leases() {
		d.Leases = append(d.Leases, Lease{Partition: l.Partition, Epoch: l.Epoch, Expires: l.Expires})
	}
	return d
}

package api

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/findstore"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

// clusterSummary counts the instances and the backlog of a distributed
// setup.
type clusterSummary struct {
	Read time.Time `json:"read"`
	// Instances counts the current boots by role and health. A process
	// that stopped normally counts as "stopped", not as "offline".
	Instances map[string]map[string]int `json:"instances"`
	// Partitions is the partition count; Leased have a valid lease.
	Partitions    int `json:"partitions"`
	Leased        int `json:"leased_partitions"`
	PendingEvents int `json:"pending_events"`
	// Storage is the type and the identity of the shared storage, without
	// credentials.
	Storage config.StorageIdentity `json:"storage"`
	// KafkaTopic is the topic of kafka_log, empty when the shared storage is
	// the log.
	KafkaTopic string   `json:"kafka_topic,omitempty"`
	Errors     []string `json:"errors,omitempty"`
	// Warnings tell of a role that has no running instance.
	Warnings []string `json:"warnings,omitempty"`
	// StatusInterval is the shortest heartbeat interval of the running
	// instances: a refresh that is faster shows nothing new.
	StatusInterval time.Duration `json:"status_interval_ns,omitempty"`
	// ShowGone is cluster.show_gone: how long the diagram shows a
	// process that stopped or went away.
	ShowGone time.Duration `json:"show_gone_ns"`
}

// instancePage is one page of instances.
type instancePage struct {
	Total     int                `json:"total"`
	Offset    int                `json:"offset"`
	Limit     int                `json:"limit"`
	Instances []cluster.Instance `json:"instances"`
	Read      time.Time          `json:"read"`
}

// partitionList is the state of each archive partition.
type partitionList struct {
	Read       time.Time           `json:"read"`
	Partitions []cluster.Partition `json:"partitions"`
	Errors     []string            `json:"errors,omitempty"`
}

// clusterRoutes are the routes of Main's cluster view (docs/cluster.md).
func (s *Server) clusterRoutes(h route) {
	h("GET /api/v1/cluster", do("Count the instances by role and health, and the leased partitions and "+
		"pending events of the archive, and tell the type and the identity of the shared storage, "+
		"and the topic of the Kafka log (Main only)", s.clusterSummary))
	h("GET /api/v1/cluster/instances", do("List the instance boots from the status registry, a page at a time "+
		"(Main only). Older boots of an instance have older_boot", s.instances).
		withQuery("role", "health", "instance", "current", "offset", "limit"))
	h("GET /api/v1/cluster/instances/{instance}", do("Get all boots of one instance, newest first, with "+
		"their details (Main only)", s.instance))
	h("POST /api/v1/cluster/instances/{instance}/reload", do("Make an ingestor or an analyzer read its config "+
		"file again, as SIGHUP does (Main only)", s.reloadInstance))
	h("GET /api/v1/cluster/commands", do("List the audit records of the commands that Main sent to the "+
		"ingestors (who, what, when, outcome; no payloads), newest first (Main only)", s.commandAudit).
		withQuery("instance", "limit"))
	h("GET /api/v1/cluster/partitions", do("List the archive partitions with their lease holder and the "+
		"backlog of its streams: the 10 with the most pending events, or all of them with partition (Main only)",
		s.partitions).withQuery("partition"))
	h("GET /api/v1/cluster/findings", do("List the committed findings of each partition: the state (ok, empty, "+
		"stale, missing, bad), the snapshot time, the marks and checkpoints of at most 10 streams (the ones "+
		"that wait first), and the usage of the detector caps (Main only)", s.findingSnapshots))
}

// reloadInstance sends the reload command. A reload can change receivers
// and destinations, so it needs a traffic editor.
func (s *Server) reloadInstance(r *http.Request) (cluster.ReloadReport, error) {
	snap, err := s.snapshot(r.Context())
	if err != nil {
		return cluster.ReloadReport{}, err
	}
	if s.Remote == nil {
		return cluster.ReloadReport{}, errNoCluster
	}
	if err := s.trafficEditor(r); err != nil {
		return cluster.ReloadReport{}, err
	}
	id := r.PathValue("instance")
	list, _ := snap.Select(cluster.Filter{Instance: id, Current: true}, 0, 1)
	if len(list) == 0 || list[0].Health == registry.HealthOffline {
		return cluster.ReloadReport{}, httpError{http.StatusNotFound, id + " is not running"}
	}
	if list[0].Role == registry.RoleMain {
		return cluster.ReloadReport{}, httpError{http.StatusBadRequest, "reload Main with POST /api/v1/config/reload"}
	}
	rep, err := s.Remote.Reload(r.Context(), id)
	if err != nil {
		return rep, remoteFailed(err)
	}
	return rep, nil
}

// findingList is the state of the committed findings of each partition.
type findingList struct {
	Partitions []findstore.Partition `json:"partitions"`
	// StaleAfter is how long a partition with waiting segments can go
	// without a commit before it is stale.
	StaleAfter string `json:"stale_after"`
}

func (s *Server) findingSnapshots(r *http.Request) (findingList, error) {
	if s.Live == nil || s.Live.Durable == nil {
		return findingList{}, errNoCluster
	}
	parts := slices.Clone(s.Live.Snapshots(r.Context()))
	for i := range parts {
		parts[i].Positions = most(parts[i].Positions, func(a, b findstore.Position) int {
			switch {
			case a.Waiting == b.Waiting:
				return a.Since.Compare(b.Since)
			case a.Waiting:
				return -1
			}
			return 1
		})
	}
	return findingList{Partitions: parts, StaleAfter: s.Live.Durable.StaleAfter.String()}, nil
}

// shownStreams is the most streams of each partition in a list of all
// partitions: a partition has a stream for each start of an ingestor.
const shownStreams = 10

// most is the first shownStreams of list in the order of compare. A shorter
// list stays as it is.
func most[T any](list []T, compare func(a, b T) int) []T {
	if len(list) <= shownStreams {
		return list
	}
	list = slices.Clone(list)
	slices.SortStableFunc(list, compare)
	return list[:shownStreams]
}

var errNoCluster = httpError{http.StatusNotFound, "the cluster view is only in the main role"}

func (s *Server) snapshot(ctx context.Context) (*cluster.Snapshot, error) {
	if s.Cluster == nil {
		return nil, errNoCluster
	}
	return s.Cluster.Get(ctx, time.Now())
}

func (s *Server) clusterSummary(r *http.Request) (clusterSummary, error) {
	snap, err := s.snapshot(r.Context())
	if err != nil {
		return clusterSummary{}, err
	}
	out := clusterSummary{
		Read: snap.Read, Instances: map[string]map[string]int{}, Partitions: len(snap.Partitions), Errors: snap.Errors,
		ShowGone: s.clusterConfig().ShowGone.D(), Storage: s.sharedStorage().Identity(),
	}
	if s.Config != nil && s.Config.KafkaLog != nil {
		out.KafkaTopic = s.Config.KafkaLog.Topic
	}
	for _, in := range snap.Instances {
		if in.Older {
			continue
		}
		if out.Instances[in.Role] == nil {
			out.Instances[in.Role] = map[string]int{}
		}
		out.Instances[in.Role][countAs(in)]++
		if in.Health != registry.HealthOffline && (out.StatusInterval == 0 || in.Interval < out.StatusInterval) {
			out.StatusInterval = in.Interval
		}
	}
	for _, p := range snap.Partitions {
		if p.Leased {
			out.Leased++
		}
		out.PendingEvents += p.PendingEvents
	}
	out.Warnings = roleWarnings(out)
	return out, nil
}

// countAs is the health of a boot in the summary: a normal stop is no
// failure, so it is not "offline".
func countAs(in cluster.Instance) string {
	if in.Health == registry.HealthOffline && in.State == registry.StateStopped {
		return string(registry.StateStopped)
	}
	return string(in.Health)
}

// roleWarnings tell of the ingestor and analyzer roles without a running
// instance (up or stale: an instance goes offline only after 10 missed
// heartbeats, so a short gap does not warn).
func roleWarnings(s clusterSummary) []string {
	running := func(role string) bool {
		h := s.Instances[role]
		return h[string(registry.HealthUp)]+h[string(registry.HealthStale)] > 0
	}
	var out []string
	if !running(registry.RoleIngestor) {
		out = append(out, "No ingestor is running: the cluster receives no telemetry.")
	}
	if !running(registry.RoleAnalyzer) {
		out = append(out, fmt.Sprintf("No analyzer is running: %d events wait in the archive, and the archive "+
			"grows (the analyzers run its retention). Captures and findings do not change.", s.PendingEvents))
	}
	return out
}

func (s *Server) instances(r *http.Request) (instancePage, error) {
	snap, err := s.snapshot(r.Context())
	if err != nil {
		return instancePage{}, err
	}
	q := r.URL.Query()
	f := cluster.Filter{
		Role: q.Get("role"), Health: q.Get("health"), Instance: q.Get("instance"), Current: q.Get("current") == "true",
	}
	offset, limit := max(intParam(r, "offset", 0), 0), min(max(intParam(r, "limit", 50), 1), 500)
	list, total := snap.Select(f, offset, limit)
	if list == nil {
		list = []cluster.Instance{}
	}
	return instancePage{Total: total, Offset: offset, Limit: limit, Instances: list, Read: snap.Read}, nil
}

func (s *Server) instance(r *http.Request) ([]cluster.Instance, error) {
	snap, err := s.snapshot(r.Context())
	if err != nil {
		return nil, err
	}
	list, _ := snap.Select(cluster.Filter{Instance: r.PathValue("instance")}, 0, 0)
	if len(list) == 0 {
		return nil, httpError{http.StatusNotFound, "no status of instance " + r.PathValue("instance")}
	}
	return list, nil
}

func (s *Server) partitions(r *http.Request) (partitionList, error) {
	snap, err := s.snapshot(r.Context())
	if err != nil {
		return partitionList{}, err
	}
	out := partitionList{Read: snap.Read, Errors: snap.Errors}
	if q := r.URL.Query().Get("partition"); q != "" {
		p, err := strconv.Atoi(q)
		if err != nil || p < 0 || p >= len(snap.Partitions) {
			return out, httpError{http.StatusNotFound, "no partition " + q}
		}
		out.Partitions = snap.Partitions[p : p+1]
		return out, nil
	}
	out.Partitions = make([]cluster.Partition, len(snap.Partitions))
	for i, p := range snap.Partitions {
		p.Streams = most(p.Streams, func(a, b archive.Backlog) int { return cmp.Compare(b.Events, a.Events) })
		out.Partitions[i] = p
	}
	return out, nil
}

// auditPage is the audit records of the commands of Main.
type auditPage struct {
	Records []cluster.AuditRecord `json:"records"`
	Errors  []string              `json:"errors,omitempty"`
}

// commandAudit reads the audit records of each ingestor in the registry
// (or of one), newest first.
func (s *Server) commandAudit(r *http.Request) (auditPage, error) {
	snap, err := s.snapshot(r.Context())
	if err != nil {
		return auditPage{}, err
	}
	if s.Remote == nil {
		return auditPage{}, errNoCluster
	}
	limit := min(max(intParam(r, "limit", 100), 1), 1000)
	only := r.URL.Query().Get("instance")
	var ids []string
	for _, in := range snap.Instances {
		if in.Role == registry.RoleIngestor && !slices.Contains(ids, in.Instance) && (only == "" || in.Instance == only) {
			ids = append(ids, in.Instance)
		}
	}
	var out auditPage
	if out.Records, err = s.Remote.C.Audit(r.Context(), ids, limit); err != nil {
		out.Errors = strings.Split(err.Error(), "\n")
	}
	slices.SortFunc(out.Records, func(a, b cluster.AuditRecord) int { return b.Done.Compare(a.Done) })
	return out, nil
}

package ingest

import (
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// Counters count what the boundary, the publisher and the worker did. They
// are safe for concurrent use.
type Counters struct {
	role atomic.Pointer[string]

	Published      atomic.Uint64
	PublishedBytes atomic.Uint64
	PublishFailed  atomic.Uint64
	TooLarge       atomic.Uint64
	// Offloaded counts the payloads written to the payload store.
	Offloaded atomic.Uint64
	// PublishNanos is the sum of the publish waits; with Published and
	// PublishFailed it gives the mean wait.
	PublishNanos atomic.Uint64
	// topics is the replication of the internal topics (ingestor).
	topics atomic.Pointer[[]TopicDurability]
	// byLabel are the published and failed events of each source label
	// (Event.SourceLabel).
	byLabel sync.Map

	Consumed      atomic.Uint64
	Duplicates    atomic.Uint64
	Invalid       atomic.Uint64
	HandleFailed  atomic.Uint64
	Commits       atomic.Uint64
	CommitFailed  atomic.Uint64
	Archived      atomic.Uint64
	ArchivedBytes atomic.Uint64
	ArchiveFailed atomic.Uint64
	// SourceCommits counts the commits of the source Kafka receiver.
	SourceCommits atomic.Uint64

	mu      sync.Mutex
	lastErr string
	lastAt  time.Time
}

// LabelCounts are the events of one source protocol.
type LabelCounts struct {
	Published uint64 `json:"published"`
	Failed    uint64 `json:"failed"`
}

type labelCounts struct{ published, failed atomic.Uint64 }

func (c *Counters) label(ev *Event) *labelCounts {
	l := ev.SourceLabel()
	if v, ok := c.byLabel.Load(l); ok {
		return v.(*labelCounts) //nolint:forcetypeassert // only this type is stored
	}
	v, _ := c.byLabel.LoadOrStore(l, &labelCounts{})
	return v.(*labelCounts) //nolint:forcetypeassert // only this type is stored
}

func (c *Counters) published(ev *Event, bytes int) {
	c.Published.Add(1)
	c.PublishedBytes.Add(uint64(bytes)) //nolint:gosec // a size
	c.label(ev).published.Add(1)
}

// failed counts an event that did not cross the boundary, by its source
// protocol, and keeps the error. Each failure is logged: for UDP it is the
// only trace of the lost datagram.
func (c *Counters) failed(ev *Event, err error) {
	c.PublishFailed.Add(1)
	c.label(ev).failed.Add(1)
	c.fail(err)
	slog.Warn("ingest: event not published", "protocol", ev.SourceLabel(), "event_id", ev.ID, "err", err)
}

// ByProtocol returns the counts of each source label.
func (c *Counters) ByProtocol() map[string]LabelCounts {
	out := map[string]LabelCounts{}
	c.byLabel.Range(func(k, v any) bool {
		// Only strings and *labelCounts are stored.
		l := v.(*labelCounts) //nolint:forcetypeassert // see above
		key := k.(string)     //nolint:forcetypeassert // see above
		out[key] = LabelCounts{Published: l.published.Load(), Failed: l.failed.Load()}
		return true
	})
	return out
}

// Stats are the counters of the whole process.
var Stats = &Counters{}

// SetRole sets the role that Status shows.
func (c *Counters) SetRole(r string) { c.role.Store(&r) }

// Role is the role of the process (standalone when not set).
func (c *Counters) Role() string {
	if r := c.role.Load(); r != nil {
		return *r
	}
	return "standalone"
}

func (c *Counters) fail(err error) {
	c.mu.Lock()
	c.lastErr, c.lastAt = err.Error(), time.Now()
	c.mu.Unlock()
}

// Status is the JSON view of the counters.
type Status struct {
	Role           string  `json:"role"`
	Published      uint64  `json:"published"`
	PublishedBytes uint64  `json:"published_bytes"`
	PublishFailed  uint64  `json:"publish_failed"`
	TooLarge       uint64  `json:"too_large"`
	Offloaded      uint64  `json:"offloaded_payloads"`
	PublishSeconds float64 `json:"publish_seconds_total"`
	// ByProtocol are the published and failed events of each source
	// protocol (otlp_grpc, jaeger_udp and so on).
	ByProtocol    map[string]LabelCounts `json:"by_protocol"`
	Consumed      uint64                 `json:"consumed"`
	Duplicates    uint64                 `json:"duplicates"`
	Invalid       uint64                 `json:"invalid"`
	HandleFailed  uint64                 `json:"handle_failed"`
	Commits       uint64                 `json:"commits"`
	CommitFailed  uint64                 `json:"commit_failed"`
	Archived      uint64                 `json:"archived_objects"`
	ArchivedBytes uint64                 `json:"archived_bytes"`
	ArchiveFailed uint64                 `json:"archive_failed"`
	SourceCommits uint64                 `json:"source_commits"`
	LastError     string                 `json:"last_error,omitempty"`
	LastErrorAt   *time.Time             `json:"last_error_at,omitempty"`
	// Topics is the replication of the internal topics, as the ingestor
	// read it at start.
	Topics []TopicDurability `json:"topics,omitempty"`
}

// Status reads the counters.
func (c *Counters) Status() Status {
	s := Status{
		Role: c.Role(), Published: c.Published.Load(), PublishedBytes: c.PublishedBytes.Load(),
		PublishFailed: c.PublishFailed.Load(), TooLarge: c.TooLarge.Load(), Offloaded: c.Offloaded.Load(),
		PublishSeconds: float64(c.PublishNanos.Load()) / 1e9, ByProtocol: c.ByProtocol(),
		Consumed: c.Consumed.Load(), Duplicates: c.Duplicates.Load(), Invalid: c.Invalid.Load(),
		HandleFailed: c.HandleFailed.Load(), Commits: c.Commits.Load(), CommitFailed: c.CommitFailed.Load(),
		Archived: c.Archived.Load(), ArchivedBytes: c.ArchivedBytes.Load(), ArchiveFailed: c.ArchiveFailed.Load(),
		SourceCommits: c.SourceCommits.Load(),
	}
	if t := c.topics.Load(); t != nil {
		s.Topics = *t
	}
	c.mu.Lock()
	if c.lastErr != "" {
		t := c.lastAt
		s.LastError, s.LastErrorAt = c.lastErr, &t
	}
	c.mu.Unlock()
	return s
}

package ingest

import (
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// Counters count what the boundary did. They are safe for concurrent use.
type Counters struct {
	// TooLarge counts the events over the limit, also without payloads.
	TooLarge atomic.Uint64
	// Offloaded counts the payloads written to payload objects.
	Offloaded atomic.Uint64
	// WaitNanos is the sum of the waits for the durable write.
	WaitNanos atomic.Uint64
	// SourceCommits counts the commits of the source Kafka receiver.
	SourceCommits atomic.Uint64
	// DeliveriesWritten and DeliveriesDropped count the delivery results
	// (Deliveries).
	DeliveriesWritten, DeliveriesDropped atomic.Uint64
	// byLabel are the accepted and failed events of each source label
	// (Event.SourceLabel).
	byLabel sync.Map

	mu      sync.Mutex
	lastErr string
	lastAt  time.Time
}

// LabelCounts are the events of one source protocol.
type LabelCounts struct {
	Accepted uint64 `json:"accepted"`
	Failed   uint64 `json:"failed"`
}

type labelCounts struct{ accepted, failed atomic.Uint64 }

func (c *Counters) label(ev *Event) *labelCounts {
	l := ev.SourceLabel()
	if v, ok := c.byLabel.Load(l); ok {
		return v.(*labelCounts) //nolint:forcetypeassert // only this type is stored
	}
	v, _ := c.byLabel.LoadOrStore(l, &labelCounts{})
	return v.(*labelCounts) //nolint:forcetypeassert // only this type is stored
}

func (c *Counters) accepted(ev *Event) { c.label(ev).accepted.Add(1) }

// failed counts an event that did not cross the boundary, by its source
// protocol, and keeps the error. Each failure is logged: for UDP it is the
// only trace of the lost datagram.
func (c *Counters) failed(ev *Event, err error) {
	c.label(ev).failed.Add(1)
	c.mu.Lock()
	c.lastErr, c.lastAt = err.Error(), time.Now()
	c.mu.Unlock()
	slog.Warn("ingest: event not written", "protocol", ev.SourceLabel(), "event_id", ev.ID, "err", err)
}

// ByProtocol returns the counts of each source label.
func (c *Counters) ByProtocol() map[string]LabelCounts {
	out := map[string]LabelCounts{}
	c.byLabel.Range(func(k, v any) bool {
		// Only strings and *labelCounts are stored.
		l := v.(*labelCounts) //nolint:forcetypeassert // see above
		key := k.(string)     //nolint:forcetypeassert // see above
		out[key] = LabelCounts{Accepted: l.accepted.Load(), Failed: l.failed.Load()}
		return true
	})
	return out
}

// LastError is the last error of the boundary and its time; empty when
// there was none.
func (c *Counters) LastError() (string, time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastErr, c.lastAt
}

// Stats are the counters of the whole process.
var Stats = &Counters{}

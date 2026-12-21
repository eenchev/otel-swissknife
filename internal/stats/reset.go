package stats

import (
	"maps"
	"time"
)

// Baseline is the counters of one process at a logical reset of Main:
// Main shows the counters minus the baseline (docs/cluster.md#reset-on-main).
type Baseline struct {
	Requests    uint64            `json:"requests"`
	Items       uint64            `json:"items"`
	Bytes       uint64            `json:"bytes"`
	ErrorItems  uint64            `json:"error_items"`
	Rejected    uint64            `json:"rejected"`
	RejectedBy  map[string]uint64 `json:"rejected_by_reason,omitempty"`
	ByTransport map[string]uint64 `json:"by_transport,omitempty"`
}

// BaselineOf is the counters of s.
func BaselineOf(s Summary) Baseline {
	return Baseline{
		Requests: s.Requests, Items: s.Items, Bytes: s.Bytes, ErrorItems: s.ErrorItems, Rejected: s.Rejected,
		RejectedBy: maps.Clone(s.RejectedBy), ByTransport: maps.Clone(s.ByTransport),
	}
}

// Minus is s with the counters of b taken off, never below 0. The rates
// stay: a rate is the same for the counter and for the counter minus a
// constant.
func (s Summary) Minus(b Baseline) Summary {
	s.Requests = sub(s.Requests, b.Requests)
	s.Items = sub(s.Items, b.Items)
	s.Bytes = sub(s.Bytes, b.Bytes)
	s.ErrorItems = sub(s.ErrorItems, b.ErrorItems)
	s.Rejected = sub(s.Rejected, b.Rejected)
	s.RejectedBy = subMap(s.RejectedBy, b.RejectedBy)
	s.ByTransport = subMap(s.ByTransport, b.ByTransport)
	return s
}

// ResetInfo tells what a logical reset of Main changed in a detail.
type ResetInfo struct {
	Time  time.Time `json:"time"`
	Actor string    `json:"actor,omitempty"`
	// Approximate is true when a process has counts from before the
	// reset that Main cannot take off: it had no record at the reset.
	Approximate bool `json:"approximate,omitempty"`
	// NotReset names the fields that a reset does not change: the top
	// lists, the attribute catalog, the last seen time, and the values of
	// the history window.
	NotReset []string `json:"not_reset"`
}

// NotReset are the fields of a Detail that a logical reset keeps.
var NotReset = []string{
	"top_names", "top_services", "types", "history", "events", "latency_p95_ms", "span_duration",
	"destinations", "last_seen", "attributes",
}

func sub(a, b uint64) uint64 {
	if b > a {
		return 0
	}
	return a - b
}

func subMap(m, b map[string]uint64) map[string]uint64 {
	out := make(map[string]uint64, len(m))
	for k, v := range m {
		if n := sub(v, b[k]); n > 0 {
			out[k] = n
		}
	}
	return out
}

package stats

import (
	"cmp"
	"maps"
	"slices"
	"strings"
)

// Window is the sum of the per-second history over a time range: the
// row of one step of the stats history.
type Window struct {
	Requests uint64 `json:"requests,omitempty"`
	Items    uint64 `json:"items,omitempty"`
	Bytes    uint64 `json:"bytes,omitempty"`
	Errors   uint64 `json:"errors,omitempty"`
	Rejected uint64 `json:"rejected,omitempty"`
	Failed   uint64 `json:"failed,omitempty"`
	Samples  uint64 `json:"samples,omitempty"`
	// Latency and Duration are bucket counts (LatencyBoundsMs, then +Inf)
	// of the send latency and of the span duration; nil when empty.
	Latency  []uint64 `json:"latency,omitempty"`
	Duration []uint64 `json:"duration,omitempty"`
	// Dests are the items sent to each destination and failed by it.
	Dests  []DestFailed `json:"dests,omitempty"`
	Events []Event      `json:"events,omitempty"`
}

// LatencyBoundsMs are the bucket upper bounds of Window.Latency and
// Window.Duration, in milliseconds.
func LatencyBoundsMs() []float64 { return slices.Clone(latencyBoundsMs) }

// Empty reports whether nothing happened in the window.
func (w *Window) Empty() bool {
	return w.Requests == 0 && w.Items == 0 && w.Rejected == 0 && w.Failed == 0 && len(w.Events) == 0 &&
		len(w.Dests) == 0 && w.Latency == nil
}

// Add adds o to w.
func (w *Window) Add(o Window) {
	w.Requests += o.Requests
	w.Items += o.Items
	w.Bytes += o.Bytes
	w.Errors += o.Errors
	w.Rejected += o.Rejected
	w.Failed += o.Failed
	w.Samples += o.Samples
	w.Latency = addCounts(w.Latency, o.Latency)
	w.Duration = addCounts(w.Duration, o.Duration)
	if len(o.Events) > 0 { // o can be older than w, or of another process
		w.Events = append(slices.Clone(w.Events), o.Events...)
		slices.SortStableFunc(w.Events, func(a, b Event) int { return cmp.Compare(a.Time, b.Time) })
	}
	if len(w.Events) > maxEvents {
		w.Events = w.Events[len(w.Events)-maxEvents:]
	}
	if len(o.Dests) > 0 {
		m := map[string]DestFailed{}
		for _, d := range append(slices.Clone(w.Dests), o.Dests...) {
			t := m[d.Name]
			t.Name, t.Items, t.Failed = d.Name, t.Items+d.Items, t.Failed+d.Failed
			m[d.Name] = t
		}
		w.Dests = slices.SortedFunc(maps.Values(m), func(a, b DestFailed) int { return strings.Compare(a.Name, b.Name) })
	}
}

func addCounts(a, b []uint64) []uint64 {
	if b == nil {
		return a
	}
	if a == nil {
		a = make([]uint64, len(b))
	}
	for i := range min(len(a), len(b)) {
		a[i] += b[i]
	}
	return a
}

// PercentilesOf returns the p50, p95 and p99 of bucket counts of a Window,
// or nil when there are no counts.
func PercentilesOf(counts []uint64) *Percentiles {
	if len(counts) != latencyBuckets {
		return nil
	}
	return percentilesOf(counts)
}

// Window sums the per-second history of the seconds [from, to) (Unix
// seconds). Only the last 6.5 minutes are kept: older seconds count as
// empty.
func (s *Signal) Window(from, to int64) Window {
	s.mu.Lock()
	defer s.mu.Unlock()
	var w Window
	var lat, dur [latencyBuckets]uint64
	var nLat, nDur uint64
	for sec := from; sec < to; sec++ {
		bk := &s.history[((sec%ringSeconds)+ringSeconds)%ringSeconds]
		if bk.sec != sec {
			continue
		}
		w.Requests += bk.requests
		w.Items += bk.items
		w.Bytes += bk.bytes
		w.Errors += bk.errors
		w.Rejected += bk.rejected
		w.Failed += bk.failed
		w.Samples += bk.samples
		for i := range bk.latency {
			lat[i] += uint64(bk.latency[i])
			dur[i] += uint64(bk.duration[i])
			nLat += uint64(bk.latency[i])
			nDur += uint64(bk.duration[i])
		}
	}
	if nLat > 0 {
		w.Latency = lat[:]
	}
	if nDur > 0 {
		w.Duration = dur[:]
	}
	for name, dw := range s.dests {
		t := DestFailed{Name: name}
		for sec := from; sec < to; sec++ {
			if ds := &dw[((sec%ringSeconds)+ringSeconds)%ringSeconds]; ds.sec == sec {
				t.Items += ds.items
				t.Failed += ds.failed
			}
		}
		if t.Items > 0 || t.Failed > 0 {
			w.Dests = append(w.Dests, t)
		}
	}
	slices.SortFunc(w.Dests, func(a, b DestFailed) int { return strings.Compare(a.Name, b.Name) })
	for _, e := range s.events {
		if e.Time >= from && e.Time < to {
			w.Events = append(w.Events, e)
		}
	}
	return w
}

// Point returns the window as one point of the chart at time t, with the
// span duration percentiles.
func (w *Window) Point(t int64) Point {
	p := Point{
		Time: t, Requests: w.Requests, Items: w.Items, Bytes: w.Bytes, Errors: w.Errors,
		Rejected: w.Rejected, Failed: w.Failed, Samples: w.Samples,
	}
	if q := PercentilesOf(w.Duration); q != nil {
		p.DurationP50Ms, p.DurationP95Ms, p.DurationP99Ms = q.P50Ms, q.P95Ms, q.P99Ms
	}
	return p
}

// Tops returns copies of the cumulative counters of the top lists:
// "service" and "name".
func (s *Signal) Tops() map[string]map[string]uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return map[string]map[string]uint64{"service": maps.Clone(s.services), "name": maps.Clone(s.names)}
}

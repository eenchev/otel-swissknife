package stats

import (
	"slices"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/numutil"
)

// The kinds of a timeline event.
const (
	EventReload   = "reload"    // the config file was read again
	EventFaultOn  = "fault_on"  // fault injection started on a destination
	EventFaultOff = "fault_off" // fault injection stopped on a destination
	EventDown     = "down"      // a destination started to fail
	EventUp       = "up"        // a destination answers OK again
)

const (
	maxEvents      = 50 // events kept per signal
	latencyBuckets = 17 // len(latencyBoundsMs) + 1
)

// latencyBoundsMs are the bucket upper bounds of the per-second send
// latency counts; the last bucket is +Inf.
var latencyBoundsMs = []float64{
	0.5, 1, 2.5, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000, 30000, 60000,
}

// Event is one thing that happened, shown as a mark on the chart.
type Event struct {
	Time int64  `json:"t"` // Unix seconds
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// Event records an event on the given signals; no signals means all.
func (r *Registry) Event(kind, text string, sigs ...model.Signal) {
	if len(sigs) == 0 {
		sigs = model.AllSignals
	}
	e := Event{Time: time.Now().Unix(), Kind: kind, Text: text}
	for _, s := range sigs {
		if sig := r.signals[s]; sig != nil {
			sig.addEvent(e)
		}
	}
}

func (s *Signal) addEvent(e Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, e)
	if len(s.events) > maxEvents {
		s.events = s.events[len(s.events)-maxEvents:]
	}
}

// destSec counts the items that one destination got and failed in one second.
type destSec struct {
	sec    int64
	items  uint64
	failed uint64
}

// destWindow is the per-second history of one destination.
type destWindow [historySeconds]destSec

// DestFailed is the window total of one destination: the items sent to it
// and the items it failed or refused.
type DestFailed struct {
	Name   string `json:"name"`
	Items  uint64 `json:"items"`
	Failed uint64 `json:"failed"`
}

// Sent records the final answer of destination dest for a payload of items
// of the signal: the items it failed or refused and the send latency.
func (s *Signal) Sent(dest string, items, failed int64, latency time.Duration) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.bucketLocked(now)
	b.failed += numutil.U64(failed)
	w := s.dests[dest]
	if w == nil {
		w = &destWindow{}
		s.dests[dest] = w
	}
	sec := now.Unix()
	ds := &w[sec%historySeconds]
	if ds.sec != sec {
		*ds = destSec{sec: sec}
	}
	ds.items += numutil.U64(items)
	ds.failed += numutil.U64(failed)
	b.latency[bucketOf(float64(latency.Microseconds())/1000)]++
}

// bucketOf is the index of the latency bucket of ms.
func bucketOf(ms float64) int {
	i := 0
	for i < len(latencyBoundsMs) && ms > latencyBoundsMs[i] {
		i++
	}
	return i
}

// Percentiles are estimates of a duration from buckets, in milliseconds.
type Percentiles struct {
	P50Ms float64 `json:"p50_ms"`
	P95Ms float64 `json:"p95_ms"`
	P99Ms float64 `json:"p99_ms"`
}

// percentiles are the p50, p95 and p99 of 32-bit bucket counts, or 0s
// when there are no counts.
func percentiles(c []uint32) (p50, p95, p99 float64) {
	counts := make([]uint64, len(c))
	for i, v := range c {
		counts[i] = uint64(v)
	}
	if p := percentilesOf(counts); p != nil {
		return p.P50Ms, p.P95Ms, p.P99Ms
	}
	return 0, 0, 0
}

func percentilesOf(counts []uint64) *Percentiles {
	p50 := quantile(counts, 0.5)
	if p50 == nil {
		return nil
	}
	return &Percentiles{P50Ms: *p50, P95Ms: *quantile(counts, 0.95), P99Ms: *quantile(counts, 0.99)}
}

// timelineLocked fills the events and the send latency of the history
// window, from sec "from" on.
func (s *Signal) timelineLocked(d *Detail, from int64) {
	d.Events = []Event{}
	for _, e := range s.events {
		if e.Time >= from {
			d.Events = append(d.Events, e)
		}
	}
	var counts, durs [latencyBuckets]uint64
	for sec := from; sec < from+historySeconds; sec++ {
		bk := &s.history[sec%historySeconds]
		if bk.sec == sec {
			for i := range bk.latency {
				counts[i] += uint64(bk.latency[i])
				durs[i] += uint64(bk.duration[i])
			}
		}
	}
	d.LatencyP95Ms = quantile(counts[:], 0.95)
	d.SpanDuration = percentilesOf(durs[:])
	s.destsLocked(d, from)
}

// destsLocked fills the per-destination totals of the window, sorted by
// name. A destination with nothing in the window is removed.
func (s *Signal) destsLocked(d *Detail, from int64) {
	d.Destinations = []DestFailed{}
	for name, w := range s.dests {
		t := DestFailed{Name: name}
		for i := range w {
			if w[i].sec >= from {
				t.Items += w[i].items
				t.Failed += w[i].failed
			}
		}
		if t.Items == 0 && t.Failed == 0 {
			delete(s.dests, name)
			continue
		}
		d.Destinations = append(d.Destinations, t)
	}
	slices.SortFunc(d.Destinations, func(a, b DestFailed) int { return strings.Compare(a.Name, b.Name) })
}

// quantile estimates the q-quantile of the bucket counts, with linear
// interpolation in the bucket. It is nil when there are no counts.
func quantile(counts []uint64, q float64) *float64 {
	var total uint64
	for _, c := range counts {
		total += c
	}
	if total == 0 {
		return nil
	}
	rank := q * float64(total)
	var seen float64
	v := latencyBoundsMs[len(latencyBoundsMs)-1]
	for i, c := range counts {
		if c == 0 || seen+float64(c) < rank {
			seen += float64(c)
			continue
		}
		if i < len(latencyBoundsMs) {
			lo := 0.0
			if i > 0 {
				lo = latencyBoundsMs[i-1]
			}
			v = lo + (latencyBoundsMs[i]-lo)*(rank-seen)/float64(c)
		}
		break
	}
	return &v
}

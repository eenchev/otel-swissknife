package stats

import (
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

// Sent records the final answer of one destination for a request of the
// signal: the items it failed or refused and the send latency.
func (s *Signal) Sent(failed int64, latency time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.bucketLocked(time.Now())
	b.failed += numutil.U64(failed)
	ms := float64(latency.Microseconds()) / 1000
	i := 0
	for i < len(latencyBoundsMs) && ms > latencyBoundsMs[i] {
		i++
	}
	b.latency[i]++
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
	var counts [latencyBuckets]uint64
	for sec := from; sec < from+historySeconds; sec++ {
		bk := &s.history[sec%historySeconds]
		if bk.sec == sec {
			for i, c := range bk.latency {
				counts[i] += uint64(c)
			}
		}
	}
	d.LatencyP95Ms = quantile(counts[:], 0.95)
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

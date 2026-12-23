package forwarder

import (
	"cmp"
	"slices"
	"time"
)

// Health states of a destination.
const (
	healthOK       = "ok"
	healthFailing  = "failing"
	healthIdle     = "idle"
	healthDisabled = "disabled"
)

// healthOrder is from the best to the least useful state of one destination
// on many proxies: one that fails needs a look.
var healthOrder = []string{healthDisabled, healthIdle, healthOK, healthFailing}

// Merge adds up the states of the destinations of many proxies, by name:
// the counters and the histograms add up, the latency is the average over the
// requests, and the config is the one of the first proxy.
func Merge(lists ...[]Status) []Status {
	out := []Status{}
	for _, list := range lists {
		for _, s := range list {
			i := slices.IndexFunc(out, func(o Status) bool { return o.Config.Name == s.Config.Name })
			if i < 0 {
				if s.Histograms != nil {
					s.Histograms = (&DestHistograms{}).plus(s.Histograms) // a copy
				}
				s.Backends = slices.Clone(s.Backends)
				out = append(out, s)
				continue
			}
			out[i].add(s)
		}
	}
	return out
}

func (s *Status) add(o Status) {
	if n := s.SentRequests + o.SentRequests; n > 0 {
		s.AvgLatencyMs = (s.AvgLatencyMs*float64(s.SentRequests) + o.AvgLatencyMs*float64(o.SentRequests)) / float64(n)
	}
	s.QueueDepth += o.QueueDepth
	s.QueueCapacity += o.QueueCapacity
	s.InFlight += o.InFlight
	s.SentRequests += o.SentRequests
	s.FailedReqs += o.FailedReqs
	s.DroppedReqs += o.DroppedReqs
	s.Retries += o.Retries
	s.SentItems += o.SentItems
	s.FailedItems += o.FailedItems
	s.RejectedItems += o.RejectedItems
	s.Batches += o.Batches
	if later(o.LastErrorAt, s.LastErrorAt) {
		s.LastError, s.LastErrorAt = o.LastError, o.LastErrorAt
	}
	if later(o.LastOKAt, s.LastOKAt) {
		s.LastOKAt = o.LastOKAt
	}
	if slices.Index(healthOrder, o.Health) > slices.Index(healthOrder, s.Health) {
		s.Health = o.Health
	}
	for _, b := range o.Backends {
		if !slices.Contains(s.Backends, b) {
			s.Backends = append(s.Backends, b)
		}
	}
	if o.Histograms != nil {
		s.Histograms = cmp.Or(s.Histograms, &DestHistograms{}).plus(o.Histograms)
	}
	if o.Faults != nil {
		f := *o.Faults
		if s.Faults != nil {
			f.Errors += s.Faults.Errors
			f.Timeouts += s.Faults.Timeouts
			f.Partials += s.Faults.Partials
		}
		s.Faults = &f
	}
}

func later(a, b *time.Time) bool {
	return a != nil && (b == nil || a.After(*b))
}

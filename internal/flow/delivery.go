package flow

import (
	"slices"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// Delivery is what the destinations of an ingestor did with the request of
// one ingress event. The ingestor sends it to the analyzers through the
// archive, after the last destination answered (docs/ingest.md).
type Delivery struct {
	EventID   string       `json:"event_id"`
	Signal    model.Signal `json:"signal"`
	Forwarded *int         `json:"forwarded_items,omitempty"`
	Results   []DestResult `json:"destinations"`
	// More is set when requests of the event did not end yet: another
	// delivery comes and replaces this one.
	More bool `json:"-"`
}

// Overall is Request.Overall for the results of d.
func (d *Delivery) Overall() string { return overall(d.Results) }

func overall(results []DestResult) string {
	state := StateNone
	for _, res := range results {
		if state == StateNone {
			state = StateOK
		}
		switch res.State {
		case StatePending:
			return StatePending
		case StateError, StateDropped:
			state = StateError
		case StatePartial:
			if state == StateOK {
				state = StatePartial
			}
		}
	}
	return state
}

// Delivery is the outcome of the event of the request, for the process
// that keeps its items; the request must have a source. Several requests
// can share one event (one Arrow batch): the delivery then has the outcome
// of all of them that ended.
func (r *Request) Delivery() Delivery {
	s := r.Source
	s.mu.Lock()
	defer s.mu.Unlock()
	d := Delivery{EventID: s.EventID, Signal: r.Signal, Forwarded: r.Forwarded, Results: r.Results()}
	if s.sum != nil {
		d = merge(*s.sum, s.items, d, r.Items)
	}
	// The next request changes the results of the sum: the caller gets a copy.
	sum := d
	s.sum = &sum
	s.items += r.Items
	s.ended++
	d.More = s.ended < s.Requests
	d.Results = slices.Clone(d.Results)
	return d
}

// merge adds the delivery b of a request to the delivery a of earlier
// requests of the same event; an and bn are their items.
func merge(a Delivery, an int, b Delivery, bn int) Delivery {
	if a.Forwarded != nil || b.Forwarded != nil {
		n := forwarded(a, an) + forwarded(b, bn)
		a.Forwarded = &n
	}
	for _, res := range b.Results {
		i := slices.IndexFunc(a.Results, func(o DestResult) bool { return o.Destination == res.Destination })
		if i < 0 {
			a.Results = append(a.Results, res)
			continue
		}
		worst, other := a.Results[i], res
		if rank(res.State) > rank(worst.State) {
			worst, other = res, worst
		}
		worst.Rejected += other.Rejected
		worst.Attempts = max(worst.Attempts, other.Attempts)
		worst.LatencyMs = max(worst.LatencyMs, other.LatencyMs)
		a.Results[i] = worst
	}
	return a
}

func forwarded(d Delivery, items int) int {
	if d.Forwarded == nil {
		return items
	}
	return *d.Forwarded
}

func rank(state string) int {
	return slices.Index([]string{StateOK, StatePartial, StateDropped, StateError}, state)
}

// Await marks a request that another process forwards: its state is
// pending until Deliver. Call it before other goroutines see the request.
func (r *Request) Await() { r.awaiting = true }

// Awaiting reports whether the request waits for its delivery.
func (r *Request) Awaiting() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.awaiting
}

// Deliver sets the results that the ingestor sent. A later delivery of the
// same event replaces the earlier one.
func (r *Request) Deliver(d *Delivery) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.awaiting, r.Forwarded = false, d.Forwarded
	r.results, r.order = make(map[string]*Result, len(d.Results)), nil
	for _, res := range d.Results {
		r.setLocked(res.Destination, res.Result)
	}
}

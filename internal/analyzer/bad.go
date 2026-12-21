package analyzer

import (
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/ingest"
)

// keepBad is how many bad events an analyzer keeps for its status.
const keepBad = 10

// maxBadErr is the maximum length of the error text of a bad event.
const maxBadErr = 200

// BadEvent is a skipped event, without its payload.
type BadEvent struct {
	ID       string    `json:"event_id"`
	Ingestor string    `json:"ingestor_id"`
	Signal   string    `json:"signal"`
	Protocol string    `json:"protocol"`
	Received time.Time `json:"received"`
	Skipped  time.Time `json:"skipped"`
	Error    string    `json:"error"`
}

// badRing keeps the last keepBad bad events.
type badRing struct {
	mu   sync.Mutex
	evs  []BadEvent
	next int
}

func (r *badRing) add(ev *ingest.Event, err error, now time.Time) {
	msg := err.Error()
	if len(msg) > maxBadErr {
		msg = msg[:maxBadErr] + "…"
	}
	b := BadEvent{
		ID: ev.ID, Ingestor: ev.Ingestor, Signal: string(ev.Signal), Protocol: ev.Protocol,
		Received: ev.Received, Skipped: now, Error: msg,
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.evs) < keepBad {
		r.evs = append(r.evs, b)
		return
	}
	r.evs[r.next] = b
	r.next = (r.next + 1) % keepBad
}

// list returns the kept bad events, newest first.
func (r *badRing) list() []BadEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]BadEvent, 0, len(r.evs))
	for i := range r.evs {
		j := (r.next - 1 - i + 2*keepBad) % keepBad
		if len(r.evs) < keepBad {
			j = len(r.evs) - 1 - i
		}
		out = append(out, r.evs[j])
	}
	return out
}

// BadEvents returns the last bad events that the analyzer skipped,
// newest first.
func (a *Analyzer) BadEvents() []BadEvent { return a.badEvs.list() }

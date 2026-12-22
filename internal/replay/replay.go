// Package replay sends the items of a capture again, in their original
// order and timing: at a chosen speed or rate, with the timestamps moved
// to the send time, and in a loop.
package replay

import (
	"context"
	"errors"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/jobs"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
)

// Spec is what to replay and how.
type Spec struct {
	// Capture is the capture id; Source is memory (its buffer, the
	// default) or store (the capture store).
	Capture string `json:"capture"`
	Source  string `json:"source,omitempty"`
	// From and To limit the items by capture time; zero is no limit.
	From time.Time `json:"from,omitzero"`
	To   time.Time `json:"to,omitzero"`
	// Destination is a configured destination; empty sends through the
	// proxy pipeline (counted and fanned out, not captured).
	Destination string `json:"destination,omitempty"`
	// Speed scales the original timing: 1 is real time, 10 is ten times
	// faster, 0 is as fast as possible.
	Speed float64 `json:"speed"`
	// Rate caps the requests per second (0: no cap).
	Rate float64 `json:"rate,omitempty"`
	// TimeShift moves every timestamp by how much later the request is
	// sent than it was captured, so the data looks new.
	TimeShift bool `json:"time_shift,omitempty"`
	// NewIDs gives each pass new trace and span ids.
	NewIDs bool `json:"new_ids,omitempty"`
	// Loops is the number of passes; 0 repeats until stopped.
	Loops int `json:"loops"`
}

func (s Spec) check() error {
	if s.Speed < 0 || s.Rate < 0 || s.Loops < 0 {
		return errors.New("speed, rate and loops must not be negative")
	}
	return nil
}

// manyLoops is the most passes of a replay that ends in a useful time.
const manyLoops = 1000

// endless tells whether the replay repeats until stopped, or nearly so.
func (s Spec) endless() bool { return s.Loops == 0 || s.Loops > manyLoops }

// States of a replay.
const (
	StateRunning = "running"
	StateDone    = "done"
	StateStopped = "stopped"
	StateFailed  = "failed"
)

// Status is a replay and its progress.
type Status struct {
	ID string `json:"id"`
	// Ingestor is the ingestor that runs it (Main only).
	Ingestor string    `json:"ingestor,omitempty"`
	Spec     Spec      `json:"spec"`
	Signal   string    `json:"signal"`
	State    string    `json:"state"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitzero"`
	// Total is the number of requests in one pass.
	Total    int    `json:"total"`
	Pass     int    `json:"pass"`
	Requests int    `json:"requests"`
	Items    int    `json:"items"`
	Errors   int    `json:"errors"`
	Error    string `json:"error,omitempty"` // the last error
}

// Endless tells whether the replay runs now and repeats until stopped.
func (s Status) Endless() bool { return s.State == StateRunning && s.Spec.endless() }

// Manager runs replays.
type Manager struct {
	P    *pipeline.Pipeline
	Caps *capture.Manager

	runs jobs.List[Status]
}

// run is one replay.
type run struct{ *jobs.Run[Status] }

// ErrNotFound is returned for an unknown replay.
var ErrNotFound = errors.New("replay not found")

// batch is one request to send: items that came in one export request.
type batch struct {
	at   time.Time
	recs []*capture.Record
}

// Start validates the spec, reads the items and starts the replay.
func (m *Manager) Start(spec Spec) (Status, error) {
	if err := spec.check(); err != nil {
		return Status{}, err
	}
	sig, recs, err := m.Caps.Items(spec.Capture, spec.Source, spec.From, spec.To)
	if err != nil {
		return Status{}, err
	}
	return m.StartItems(spec, sig, recs)
}

// StartItems starts the replay of recs (oldest first): the items of the
// spec, which another process read.
func (m *Manager) StartItems(spec Spec, sig model.Signal, recs []*capture.Record) (Status, error) {
	if err := spec.check(); err != nil {
		return Status{}, err
	}
	if len(recs) == 0 {
		return Status{}, errors.New("the capture has no items in this range")
	}
	q, err := compose.NewQueue(m.P, spec.Destination, sig, "replay", false, 1)
	if err != nil {
		return Status{}, err
	}
	batches := group(recs)
	ctx, cancel := context.WithCancel(context.Background())
	jr := m.runs.Start(cancel, func(id string) Status {
		return Status{
			ID: id, Spec: spec, Signal: string(sig), State: StateRunning,
			Started: time.Now(), Total: len(batches),
		}
	}, func(jr *jobs.Run[Status]) {
		defer q.Close()
		run{jr}.play(ctx, sig, batches, q)
	})
	return jr.Status(), nil
}

// group puts records (oldest first) that came in the same export request
// into one batch.
func group(recs []*capture.Record) []batch {
	var out []batch
	var last string
	for _, r := range recs {
		id := r.RequestKey()
		if n := len(out); n > 0 && id != "" && id == last {
			out[n-1].recs = append(out[n-1].recs, r)
			continue
		}
		out = append(out, batch{at: r.Captured, recs: []*capture.Record{r}})
		last = id
	}
	return out
}

// play sends the passes, then sets the final state.
func (r run) play(ctx context.Context, sig model.Signal, batches []batch, q *compose.Queue) {
	spec := r.Status().Spec
	err := error(nil)
	for pass := 1; (spec.Loops == 0 || pass <= spec.Loops) && err == nil && ctx.Err() == nil; pass++ {
		r.Update(func(s *Status) { s.Pass = pass })
		err = r.pass(ctx, sig, batches, q)
	}
	q.Wait()
	r.Update(func(s *Status) {
		s.Finished = time.Now()
		switch {
		case err != nil:
			s.State, s.Error = StateFailed, err.Error()
		case ctx.Err() != nil:
			s.State = StateStopped
		default:
			s.State = StateDone
		}
	})
}

// pass sends every batch once, at its time. A send error is counted; an
// error that stops the replay (a request that cannot be built) is
// returned.
func (r run) pass(ctx context.Context, sig model.Signal, batches []batch, q *compose.Queue) error {
	spec := r.Status().Spec
	start, first := time.Now(), batches[0].at
	var ids *compose.IDMap
	if spec.NewIDs {
		ids = compose.NewIDs()
	}
	var lastSend time.Time
	for _, b := range batches {
		due := start
		if spec.Speed > 0 {
			due = start.Add(time.Duration(float64(b.at.Sub(first)) / spec.Speed))
		}
		if spec.Rate > 0 && !lastSend.IsZero() {
			due = later(due, lastSend.Add(time.Duration(float64(time.Second)/spec.Rate)))
		}
		if !jobs.SleepUntil(ctx, due) {
			return nil
		}
		msg, err := capture.BuildRequest(sig, b.recs)
		if err != nil {
			return err
		}
		lastSend = time.Now()
		if spec.TimeShift || ids != nil {
			msg = proto.Clone(msg) // the request shares items with the capture
		}
		if spec.TimeShift {
			compose.Shift(msg, lastSend.Sub(b.at))
		}
		if ids != nil {
			ids.Apply(msg)
		}
		items := model.CountItems(msg)
		raw, err := proto.Marshal(msg)
		if err != nil {
			return err
		}
		q.Send(ctx, msg, raw, items, func(err error) { r.sent(ctx, items, err) })
	}
	return nil
}

// sent counts one send. A send that the stop ended does not count.
func (r run) sent(ctx context.Context, items int, err error) {
	if err != nil && ctx.Err() != nil {
		return
	}
	r.Update(func(s *Status) {
		s.Requests++
		s.Items += items
		if err != nil {
			s.Errors++
			s.Error = err.Error()
		}
	})
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// List returns the replays, newest first.
func (m *Manager) List() []Status { return m.runs.Statuses() }

// Get returns one replay.
func (m *Manager) Get(id string) (Status, error) {
	if st, ok := m.runs.Get(id); ok {
		return st, nil
	}
	return Status{}, ErrNotFound
}

// Stop stops a running replay.
func (m *Manager) Stop(id string) error {
	if !m.runs.Stop(id) {
		return ErrNotFound
	}
	return nil
}

// StopEndless stops the running replays that repeat until stopped, and
// notes why.
func (m *Manager) StopEndless(why string) {
	for _, st := range m.List() {
		if st.Endless() {
			m.runs.Update(st.ID, func(s *Status) { s.Error = why })
			m.runs.Stop(st.ID)
		}
	}
}

// Close stops every replay and waits until the replays end.
func (m *Manager) Close() { m.runs.Close() }

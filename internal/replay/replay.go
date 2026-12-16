// Package replay sends the items of a capture again, in their original
// order and timing: at a chosen speed or rate, with the timestamps moved
// to the send time, and in a loop.
package replay

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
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

// States of a replay.
const (
	StateRunning = "running"
	StateDone    = "done"
	StateStopped = "stopped"
	StateFailed  = "failed"
)

// Status is a replay and its progress.
type Status struct {
	ID       string    `json:"id"`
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

// Manager runs replays.
type Manager struct {
	P    *pipeline.Pipeline
	Caps *capture.Manager

	mu   sync.Mutex
	runs []*run
	next int
}

type run struct {
	mu     sync.Mutex
	st     Status
	cancel context.CancelFunc
}

const keepRuns = 20

// ErrNotFound is returned for an unknown replay.
var ErrNotFound = errors.New("replay not found")

// batch is one request to send: items that came in one export request.
type batch struct {
	at   time.Time
	recs []*capture.Record
}

// Start validates the spec, reads the items and starts the replay.
func (m *Manager) Start(spec Spec) (Status, error) {
	if spec.Speed < 0 || spec.Rate < 0 || spec.Loops < 0 {
		return Status{}, errors.New("speed, rate and loops must not be negative")
	}
	sig, recs, err := m.Caps.Items(spec.Capture, spec.Source, spec.From, spec.To)
	if err != nil {
		return Status{}, err
	}
	if len(recs) == 0 {
		return Status{}, errors.New("the capture has no items in this range")
	}
	send, closeFn, err := m.sender(spec.Destination, sig)
	if err != nil {
		return Status{}, err
	}
	batches := group(recs)
	ctx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	m.next++
	r := &run{cancel: cancel, st: Status{
		ID: strconv.Itoa(m.next), Spec: spec, Signal: string(sig), State: StateRunning,
		Started: time.Now(), Total: len(batches),
	}}
	m.runs = append(m.runs, r)
	if len(m.runs) > keepRuns && m.runs[0].status().State != StateRunning {
		m.runs = m.runs[1:]
	}
	m.mu.Unlock()
	go func() {
		defer closeFn()
		r.play(ctx, sig, batches, send)
	}()
	return r.status(), nil
}

// sendFunc sends one request and returns the error of a failed send.
type sendFunc func(ctx context.Context, msg proto.Message, items int) error

// marker keeps replayed requests out of the captures of other proxies.
var marker = map[string][]string{compose.MarkerHeader: {"replay"}}

func (m *Manager) sender(dest string, sig model.Signal) (sendFunc, func(), error) {
	if dest == "" {
		return func(ctx context.Context, msg proto.Message, _ int) error {
			raw, err := proto.Marshal(msg)
			if err != nil {
				return err
			}
			_, reply := m.P.Handle(sig, msg, raw, pipeline.Meta{
				Transport: "replay", Peer: "replay", Headers: marker, Size: len(raw), NoCapture: true,
			})
			if reply != nil {
				select {
				case o := <-reply:
					return outcomeErr(o)
				case <-ctx.Done():
				}
			}
			return nil
		}, func() {}, nil
	}
	cfg, err := compose.ResolveTarget(m.P, compose.Target{Destination: dest})
	if err != nil {
		return nil, nil, err
	}
	c, err := forwarder.NewClient(context.Background(), cfg)
	if err != nil {
		return nil, nil, err
	}
	return func(ctx context.Context, msg proto.Message, items int) error {
		raw, err := proto.Marshal(msg)
		if err != nil {
			return err
		}
		return outcomeErr(c.Send(ctx, &forwarder.Payload{
			Signal: sig, Msg: msg, Raw: raw, Headers: marker, Items: items,
			Request: flow.NewRequest(sig, "replay", "", "", len(raw), items),
		}))
	}, func() { _ = c.Close() }, nil
}

func outcomeErr(o forwarder.Outcome) error {
	if o.State == flow.StateOK {
		return nil
	}
	if o.Error != "" {
		return fmt.Errorf("%s: %s", o.Destination, o.Error)
	}
	return fmt.Errorf("%s: %s", o.Destination, o.State)
}

// group puts records (oldest first) that came in the same export request
// into one batch.
func group(recs []*capture.Record) []batch {
	var out []batch
	var last uint64
	for _, r := range recs {
		id := r.RequestID()
		if n := len(out); n > 0 && id != 0 && id == last {
			out[n-1].recs = append(out[n-1].recs, r)
			continue
		}
		out = append(out, batch{at: r.Captured, recs: []*capture.Record{r}})
		last = id
	}
	return out
}

func (r *run) status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.st
}

func (r *run) update(fn func(*Status)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fn(&r.st)
}

// play sends the passes, then sets the final state.
func (r *run) play(ctx context.Context, sig model.Signal, batches []batch, send sendFunc) {
	spec := r.st.Spec
	err := error(nil)
	for pass := 1; (spec.Loops == 0 || pass <= spec.Loops) && err == nil && ctx.Err() == nil; pass++ {
		r.update(func(s *Status) { s.Pass = pass })
		err = r.pass(ctx, sig, batches, send)
	}
	r.update(func(s *Status) {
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
func (r *run) pass(ctx context.Context, sig model.Signal, batches []batch, send sendFunc) error {
	spec := r.st.Spec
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
		if !sleepUntil(ctx, due) {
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
		sendErr := send(ctx, msg, items)
		r.update(func(s *Status) {
			s.Requests++
			s.Items += items
			if sendErr != nil {
				s.Errors++
				s.Error = sendErr.Error()
			}
		})
	}
	return nil
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// sleepUntil waits until t; false when ctx ends first.
func sleepUntil(ctx context.Context, t time.Time) bool {
	d := time.Until(t)
	if d <= 0 {
		return ctx.Err() == nil
	}
	tm := time.NewTimer(d)
	defer tm.Stop()
	select {
	case <-tm.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// List returns the replays, newest first.
func (m *Manager) List() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Status, 0, len(m.runs))
	for i := len(m.runs) - 1; i >= 0; i-- {
		out = append(out, m.runs[i].status())
	}
	return out
}

// Get returns one replay.
func (m *Manager) Get(id string) (Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.runs {
		if r.st.ID == id {
			return r.status(), nil
		}
	}
	return Status{}, ErrNotFound
}

// Stop stops a running replay.
func (m *Manager) Stop(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.runs {
		if r.st.ID == id {
			r.cancel()
			return nil
		}
	}
	return ErrNotFound
}

// Close stops every replay.
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.runs {
		r.cancel()
	}
}

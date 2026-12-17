// Package loadgen sends a composed OTLP request again and again, at a set
// rate and with a set number of workers, to test a destination or the
// proxy itself. The placeholders of the composer ({{now}}, {{trace_id}},
// {{seq}}...) and its edits make every request new.
package loadgen

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
)

// Limits of one load run.
const (
	MaxRate        = 10000
	MaxWorkers     = 64
	MaxDuration    = 24 * time.Hour
	MaxRunning     = 4
	keepRuns       = 20
	defaultWorkers = 4
	defaultSeconds = 60
)

// Spec is the request (as for the composer) and the load.
type Spec struct {
	compose.SendRequest
	// Rate is the target of requests per second.
	Rate float64 `json:"rate"`
	// DurationS stops the run after this many seconds; Requests stops it
	// after this many requests. With none of the two, the run takes 60 s.
	DurationS float64 `json:"duration_s,omitempty"`
	Requests  int     `json:"requests,omitempty"`
	// Workers is the number of requests in flight at most.
	Workers int `json:"workers,omitempty"`
	// Capture keeps the requests of the pipeline route in the captures.
	Capture bool `json:"capture,omitempty"`
}

// States of a run.
const (
	StateRunning = "running"
	StateDone    = "done"
	StateStopped = "stopped"
	StateFailed  = "failed"
)

// Status is a run and its counters.
type Status struct {
	ID string `json:"id"`
	// Spec is the spec without the request text.
	Spec     Spec      `json:"spec"`
	State    string    `json:"state"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitzero"`
	Sent     int       `json:"sent"`
	Errors   int       `json:"errors"`
	Items    int       `json:"items"`
	Bytes    int64     `json:"bytes"`
	// RateActual is the requests per second so far. It is lower than the
	// target when the workers cannot keep up.
	RateActual   float64 `json:"rate_actual"`
	LatencyAvgMs float64 `json:"latency_avg_ms"`
	LatencyMaxMs float64 `json:"latency_max_ms"`
	Error        string  `json:"error,omitempty"` // the last error
	latencySum   float64
}

// Manager runs load runs.
type Manager struct {
	P *pipeline.Pipeline

	mu   sync.Mutex
	runs []*run
	next int
	wg   sync.WaitGroup // the running runs
}

type run struct {
	mu     sync.Mutex
	st     Status
	cancel context.CancelFunc
}

// ErrNotFound is returned for an unknown run.
var ErrNotFound = errors.New("load run not found")

func (s *Spec) normalize() error {
	if s.Rate <= 0 || s.Rate > MaxRate {
		return fmt.Errorf("rate must be more than 0 and at most %d requests/s", MaxRate)
	}
	if s.Workers == 0 {
		s.Workers = defaultWorkers
	}
	if s.Workers < 0 || s.Workers > MaxWorkers {
		return fmt.Errorf("workers must be 1 to %d", MaxWorkers)
	}
	if s.DurationS < 0 || s.Requests < 0 || time.Duration(s.DurationS*float64(time.Second)) > MaxDuration {
		return fmt.Errorf("duration_s must be 0 to %.0f, and requests not negative", MaxDuration.Seconds())
	}
	if s.DurationS == 0 && s.Requests == 0 {
		s.DurationS = defaultSeconds
	}
	if err := s.route(); err != nil {
		return err
	}
	s.Repeat, s.Origin = 0, "loadgen"
	if err := s.Prepare(); err != nil {
		return err
	}
	_, _, err := compose.Build(s.SendRequest, 1) // check the request once
	return err
}

func (s *Spec) route() error {
	switch s.Route {
	case "", "direct":
		s.Route = "direct"
		if s.Target.Destination == "" {
			return errors.New("target: give the name of a configured destination")
		}
	case "proxy":
		s.Target = compose.Target{}
	default:
		return errors.New(`route must be "direct" or "proxy"`)
	}
	return nil
}

// Start checks the spec and starts the run.
func (m *Manager) Start(spec Spec) (Status, error) {
	if err := spec.normalize(); err != nil {
		return Status{}, err
	}
	m.mu.Lock()
	running := 0
	for _, r := range m.runs {
		if r.status().State == StateRunning {
			running++
		}
	}
	m.mu.Unlock()
	if running >= MaxRunning {
		return Status{}, fmt.Errorf("%d load runs are running: stop one first", running)
	}
	send, closeFn, err := compose.NewSendFunc(m.P, spec.Target.Destination, spec.Signal, "loadgen", spec.Capture)
	if err != nil {
		return Status{}, err
	}
	ctx, cancel := runContext(spec.DurationS)
	shown := spec
	shown.OTLP = ""
	m.mu.Lock()
	m.next++
	r := &run{cancel: cancel, st: Status{
		ID: strconv.Itoa(m.next), Spec: shown, State: StateRunning, Started: time.Now(),
	}}
	m.runs = append(m.runs, r)
	if len(m.runs) > keepRuns && m.runs[0].status().State != StateRunning {
		m.runs = m.runs[1:]
	}
	m.mu.Unlock()
	m.wg.Go(func() {
		defer closeFn()
		r.drive(ctx, spec, send)
	})
	return r.status(), nil
}

// runContext ends after the duration, if there is one.
func runContext(seconds float64) (context.Context, context.CancelFunc) {
	if seconds > 0 {
		return context.WithTimeout(context.Background(), time.Duration(seconds*float64(time.Second)))
	}
	return context.WithCancel(context.Background())
}

// drive paces the requests and hands them to the workers. A full queue
// slows the pace: the run does not drop requests.
func (r *run) drive(ctx context.Context, spec Spec, send compose.SendFunc) {
	seqs := make(chan int, spec.Workers)
	failed := make(chan error, 1)
	var wg sync.WaitGroup
	for range spec.Workers {
		wg.Go(func() {
			for seq := range seqs {
				if err := r.one(ctx, spec, seq, send); err != nil {
					select {
					case failed <- err:
					default:
					}
				}
			}
		})
	}
	stopErr := pace(ctx, spec, seqs, failed)
	close(seqs)
	wg.Wait()
	if stopErr == nil {
		select {
		case stopErr = <-failed: // a worker failed after the last request
		default:
		}
	}
	r.finish(ctx, stopErr)
}

// pace puts the request numbers in seqs at the rate, until the end of
// the run or the first error of a worker.
func pace(ctx context.Context, spec Spec, seqs chan<- int, failed <-chan error) error {
	start := time.Now()
	for seq := 1; spec.Requests == 0 || seq <= spec.Requests; seq++ {
		due := start.Add(time.Duration(float64(seq-1) / spec.Rate * float64(time.Second)))
		if !sleepUntil(ctx, due) {
			return nil
		}
		select {
		case seqs <- seq:
		case err := <-failed:
			return err
		case <-ctx.Done():
			return nil
		}
	}
	return nil
}

// one builds and sends request number seq. A send error is counted; an
// error that stops the run (a request that cannot be built) is returned.
func (r *run) one(ctx context.Context, spec Spec, seq int, send compose.SendFunc) error {
	msg, raw, err := compose.Build(spec.SendRequest, seq) //nolint:contextcheck // the OTTL chain takes no context
	if err != nil {
		return err
	}
	items := model.CountItems(msg)
	t0 := time.Now()
	sendErr := send(ctx, msg, raw, items)
	ms := float64(time.Since(t0).Microseconds()) / 1000
	r.mu.Lock()
	defer r.mu.Unlock()
	s := &r.st
	if ctx.Err() != nil && sendErr != nil {
		return nil // stopped during the send: not an error of the target
	}
	s.Sent++
	s.Items += items
	s.Bytes += int64(len(raw))
	s.latencySum += ms
	s.LatencyAvgMs = s.latencySum / float64(s.Sent)
	s.LatencyMaxMs = max(s.LatencyMaxMs, ms)
	if el := time.Since(s.Started).Seconds(); el > 0 {
		s.RateActual = float64(s.Sent) / el
	}
	if sendErr != nil {
		s.Errors++
		s.Error = sendErr.Error()
	}
	return nil
}

func (r *run) finish(ctx context.Context, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := &r.st
	s.Finished = time.Now()
	if el := s.Finished.Sub(s.Started).Seconds(); el > 0 {
		s.RateActual = float64(s.Sent) / el
	}
	switch {
	case err != nil:
		s.State, s.Error = StateFailed, err.Error()
	case errors.Is(ctx.Err(), context.Canceled):
		s.State = StateStopped
	default:
		s.State = StateDone // the duration or the number of requests is reached
	}
}

func (r *run) status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.st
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

// List returns the runs, newest first.
func (m *Manager) List() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Status, 0, len(m.runs))
	for i := len(m.runs) - 1; i >= 0; i-- {
		out = append(out, m.runs[i].status())
	}
	return out
}

func (m *Manager) find(id string) *run {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.runs {
		if r.st.ID == id {
			return r
		}
	}
	return nil
}

// Get returns one run.
func (m *Manager) Get(id string) (Status, error) {
	if r := m.find(id); r != nil {
		return r.status(), nil
	}
	return Status{}, ErrNotFound
}

// Stop stops a run.
func (m *Manager) Stop(id string) error {
	r := m.find(id)
	if r == nil {
		return ErrNotFound
	}
	r.cancel()
	return nil
}

// Close stops every run and waits until the runs end.
func (m *Manager) Close() {
	m.mu.Lock()
	for _, r := range m.runs {
		r.cancel()
	}
	m.mu.Unlock()
	m.wg.Wait()
}

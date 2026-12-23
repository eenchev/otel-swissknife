package pipesim

import (
	"fmt"
	"hash/fnv"
	"slices"
	"sort"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// Delivery is how a destination's queue, workers and retries would
// handle the sends, with the answers of the capture or of the faults.
type Delivery struct {
	// Answers is where the answers come from: capture, faults or none
	// (every send is OK at once).
	Answers  string `json:"answers"`
	Attempts int    `json:"attempts"`
	// Retried is the number of sends that needed more than one attempt.
	Retried int `json:"retried"`
	// Failed is the items of the sends that failed in the end.
	Failed int `json:"failed"`
	// QueueFull is the items of the requests that a full queue dropped.
	QueueFull int `json:"queue_full"`
	// MaxQueue is the most requests that waited in the queue at one time.
	MaxQueue int `json:"max_queue"`
	// MaxDelayMs is the longest time from the arrival of a request to the
	// end of its send, retries included.
	MaxDelayMs float64 `json:"max_delay_ms"`
}

// answer is what one attempt of a send gets.
type answer struct {
	ok, retryable bool
	latency       time.Duration
}

// answerer gives the answer of attempt n (from 1) of a send.
type answerer func(s *sent, n int) answer

// worker is one sender of a destination; free is when it is free again.
type worker struct{ free time.Time }

// replay runs the requests through the queue, the workers, the batcher
// and the retries of a destination, in time order. It gives the sends.
type replay struct {
	cfg     config.Destination
	keys    []string
	answer  answerer
	workers []worker
	open    map[string]*sent
	order   []string
	picks   []time.Time // the pick times of the admitted requests
	out     []sent
	del     Delivery
}

func newReplay(cfg config.Destination, ans answerer, source string) *replay {
	return &replay{
		cfg: cfg, keys: batchKeys(cfg), answer: ans, workers: make([]worker, max(cfg.Queue.Workers, 1)),
		open: map[string]*sent{}, del: Delivery{Answers: source},
	}
}

// deliver replays the requests of one destination.
func deliver(cfg config.Destination, reqs []Input) ([]sent, Delivery) {
	ans, source := answers(cfg, reqs)
	r := newReplay(cfg, ans, source)
	for i := range reqs {
		r.timeouts(reqs[i].Received)
		r.arrive(reqs[i])
	}
	r.timeouts(time.Time{})
	return r.out, r.del
}

// earliest is the index of the worker that is free first.
func (r *replay) earliest() int {
	best := 0
	for i, w := range r.workers {
		if w.free.Before(r.workers[best].free) {
			best = i
		}
	}
	return best
}

// arrive puts a request in the queue, or drops it when the queue is
// full; a worker then takes it.
func (r *replay) arrive(in Input) {
	// The pick times only grow (first in, first out): the requests that
	// still wait are those after the first pick that is later.
	waiting := len(r.picks) - sort.Search(len(r.picks), func(i int) bool { return r.picks[i].After(in.Received) })
	if waiting >= r.cfg.Queue.Size {
		r.del.QueueFull += model.CountItems(in.Msg)
		return
	}
	w := r.earliest()
	pick := laterOf(in.Received, r.workers[w].free)
	if n := len(r.picks); n > 0 {
		pick = laterOf(pick, r.picks[n-1])
	}
	if pick.After(in.Received) {
		r.del.MaxQueue = max(r.del.MaxQueue, waiting+1)
	}
	r.picks = append(r.picks, pick)
	if !r.cfg.Batch.Active() {
		r.send(w, pick, &sent{sig: in.Signal, reqs: []Input{in}, items: model.CountItems(in.Msg), bytes: proto.Size(in.Msg)})
		return
	}
	r.add(w, pick, in)
}

// add puts a request in its open batch at the time at, and sends the
// batches that are ready, as the batcher does.
func (r *replay) add(w int, at time.Time, in Input) {
	b := r.cfg.Batch
	n, size := model.CountItems(in.Msg), proto.Size(in.Msg)
	k := batchKey(in, r.keys)
	end := at
	if ob := r.open[k]; ob != nil && (ob.items+n > b.MaxItems || ob.bytes+size > int(b.MaxSize)) {
		delete(r.open, k)
		end = r.send(w, end, ob)
	}
	ob := r.open[k]
	if ob == nil {
		ob = &sent{sig: in.Signal, opened: at}
		r.open[k] = ob
		if !slices.Contains(r.order, k) {
			r.order = append(r.order, k)
		}
	}
	ob.reqs, ob.items, ob.bytes = append(ob.reqs, in), ob.items+n, ob.bytes+size
	if ob.items >= b.MaxItems {
		delete(r.open, k)
		r.send(w, end, ob)
	}
}

// timeouts sends the open batches whose timeout comes before the time
// until (all of them when until is zero).
func (r *replay) timeouts(until time.Time) {
	for _, k := range r.order {
		ob := r.open[k]
		if ob == nil {
			continue
		}
		due := ob.opened.Add(r.cfg.Batch.Timeout.D())
		if until.IsZero() || due.Before(until) {
			delete(r.open, k)
			w := r.earliest()
			r.send(w, laterOf(due, r.workers[w].free), ob)
		}
	}
}

// send runs one send on worker w from the time start, with its retries.
// It returns when the worker is free again.
func (r *replay) send(w int, start time.Time, s *sent) time.Time {
	end := start.Add(r.attempts(s))
	r.workers[w].free = laterOf(r.workers[w].free, end)
	for _, in := range s.reqs {
		r.del.MaxDelayMs = max(r.del.MaxDelayMs, float64(end.Sub(in.Received).Microseconds())/1000)
	}
	r.out = append(r.out, *s)
	return end
}

// attempts sends s until it is OK, the failure is not retryable or the
// retries are over, as sendWithRetry does (without the jitter). It
// gives the time that the send takes.
func (r *replay) attempts(s *sent) time.Duration {
	retry := r.cfg.Retry
	on := retry.On(r.cfg.Primary)
	backoff := retry.InitialInterval.D()
	var took time.Duration
	for n := 1; ; n++ {
		a := r.answer(s, n)
		if a.latency > r.cfg.Timeout.D() {
			a = answer{retryable: true, latency: r.cfg.Timeout.D()}
		}
		took += a.latency
		r.del.Attempts++
		if n == 2 {
			r.del.Retried++
		}
		if a.ok {
			return took
		}
		if !on || !a.retryable || took+backoff > retry.MaxElapsedTime.D() {
			r.del.Failed += s.items
			return took
		}
		took += backoff
		backoff = min(backoff*2, retry.MaxInterval.D())
	}
}

func laterOf(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// answers picks the source of the answers of a destination: its faults,
// else the answers of the capture, else OK at once.
func answers(cfg config.Destination, reqs []Input) (ans answerer, source string) {
	if cfg.Faults.Active() {
		return faultAnswer(cfg.Faults), "faults"
	}
	if !slices.ContainsFunc(reqs, func(in Input) bool { _, ok := in.Results[cfg.Name]; return ok }) {
		return func(*sent, int) answer { return answer{ok: true} }, "none"
	}
	return func(s *sent, n int) answer {
		res, ok := s.reqs[0].Results[cfg.Name]
		if !ok {
			return answer{ok: true}
		}
		return capturedAnswer(res, n)
	}, "capture"
}

// capturedAnswer repeats what the destination answered live: a send that
// took N attempts failed N-1 times, then got its final answer.
func capturedAnswer(res flow.Result, n int) answer {
	lat := time.Duration(res.LatencyMs * float64(time.Millisecond))
	final := res.State == flow.StateOK || res.State == flow.StatePartial
	attempts := max(res.Attempts, 1)
	switch {
	case final && n >= attempts:
		return answer{ok: true, latency: lat}
	case final:
		return answer{retryable: true, latency: lat}
	}
	return answer{retryable: attempts > 1 || retryableCode(res.Code), latency: lat}
}

// faultAnswer gives the answers of fault injection, the same each run:
// a hash of the send and the attempt picks the errors and timeouts.
func faultAnswer(f *config.Faults) answerer {
	return func(s *sent, n int) answer {
		lat := f.Latency.D() + f.Jitter.D()/2
		roll := float64(rollOf(s, n)%10000) / 100
		switch {
		case roll < f.TimeoutPercent:
			return answer{retryable: true, latency: time.Duration(1<<62 - 1)}
		case roll < f.TimeoutPercent+f.ErrorPercent:
			return answer{retryable: retryableCode(f.ErrorCode), latency: lat}
		}
		return answer{ok: true, latency: lat}
	}
}

func rollOf(s *sent, n int) uint32 {
	h := fnv.New32a()
	_, _ = fmt.Fprintf(h, "%d/%d/%d/%d", s.reqs[0].Received.UnixNano(), s.items, s.bytes, n)
	return h.Sum32()
}

// retryableCode tells if an OTLP failure code is retryable: the gRPC
// codes of the OTLP spec (RESOURCE_EXHAUSTED only with RetryInfo, which
// the capture does not keep), or HTTP 429, 502, 503 and 504.
func retryableCode(code string) bool {
	c := strings.ReplaceAll(strings.ToLower(code), "_", "")
	switch c {
	case "canceled", "cancelled", "deadlineexceeded", "aborted", "outofrange", "unavailable", "dataloss",
		"429", "502", "503", "504":
		return true
	}
	return false
}

// deliveryReasons are the reasons of the items that the queue or the
// retries lost.
func deliveryReasons(d Delivery, why map[string]int) {
	if d.QueueFull > 0 {
		why["queue full"] += d.QueueFull
	}
	if d.Failed > 0 {
		why["send failed: not retryable, retries off or over"] += d.Failed
	}
}

package history

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// MaxPoints is the most points that an automatic step gives.
const MaxPoints = 1500

// Query asks for the history of one signal.
type Query struct {
	Signal   model.Signal
	From, To time.Time // a zero To is now
	// Step is one of the steps of the levels; 0 picks the smallest step
	// that keeps From and gives at most MaxPoints points.
	Step time.Duration
	// Top is the length of each top list; 0 is 20.
	Top int
	// Instance is one process of a store of many (Main's cluster
	// history); empty for all.
	Instance string
}

// Many is a store with the histories of many processes (Main's cluster
// history). Its Read returns the rows of all of them: rows with the same
// time are summed.
type Many interface {
	storage.History
	// Instances are the processes whose rows Read returns.
	Instances() ([]string, error)
	// For is the store of one process.
	For(instance string) storage.History
}

// Result is the history of one signal.
type Result struct {
	Signal      model.Signal `json:"signal"`
	From        time.Time    `json:"from"`
	To          time.Time    `json:"to"`
	StepSeconds int64        `json:"step_seconds"`
	// Points has one point for each step, oldest first. The counts are
	// the totals of the step, not values per second. The last point can
	// be a step in progress.
	Points []stats.Point `json:"points"`
	// Totals are the sums of the range, with the latency and duration
	// percentiles.
	Totals Totals `json:"totals"`
	// Top are the top lists of the range ("service", "name", "flow",
	// "metric_series"), from the steps of 1h or more. Counts outside the
	// stored top of each hour are not in them.
	Top map[string][]stats.Count `json:"top"`
	// HistoryFrom is the oldest stored row of the step; zero when the step
	// has no rows yet.
	HistoryFrom time.Time `json:"history_from,omitzero"`
	// Instances are the processes whose histories are summed (Main: the
	// ingestors); absent in the other roles.
	Instances []string `json:"instances,omitempty"`
	// Missing are the processes whose rows could not be read: the sums do
	// not have their counts.
	Missing []string `json:"missing,omitempty"`
}

// Totals are the sums of a range.
type Totals struct {
	Requests uint64 `json:"requests"`
	Items    uint64 `json:"items"`
	Bytes    uint64 `json:"bytes"`
	Errors   uint64 `json:"errors"`
	Rejected uint64 `json:"rejected"`
	Failed   uint64 `json:"failed"`
	Samples  uint64 `json:"samples"`
	// LatencyP95Ms is the p95 send latency; absent when nothing was sent.
	LatencyP95Ms *float64 `json:"latency_p95_ms,omitempty"`
	// SpanDuration has the span duration percentiles; absent with no spans.
	SpanDuration *stats.Percentiles `json:"span_duration,omitempty"`
	// Destinations are the items sent to each destination and failed by it.
	Destinations []stats.DestFailed `json:"destinations"`
	// Events are the chart marks of the range, oldest first (at most 50).
	Events []stats.Event `json:"events"`
}

// ErrStep is returned for a step that no level has.
var ErrStep = errors.New("no stats resolution has this step")

// pick returns the level of the query.
func (e *Engine) pick(q Query, now time.Time) (Level, error) {
	if q.Step != 0 {
		for _, l := range e.levels {
			if l.Step == q.Step {
				return l, nil
			}
		}
		return Level{}, fmt.Errorf("%w: %v", ErrStep, q.Step)
	}
	span := q.To.Sub(q.From)
	for _, l := range e.levels {
		if now.Sub(q.From) <= l.Keep+l.Step && span/l.Step <= MaxPoints {
			return l, nil
		}
	}
	return e.levels[len(e.levels)-1], nil
}

// Query reads the history of one signal.
func (e *Engine) Query(q Query, now time.Time) (Result, error) {
	if q.To.IsZero() || q.To.After(now) {
		q.To = now
	}
	if !q.From.Before(q.To) {
		return Result{}, errors.New("from must be before to")
	}
	if q.Top <= 0 {
		q.Top = 20
	}
	l, err := e.pick(q, now)
	if err != nil {
		return Result{}, err
	}
	sec := int64(l.Step / time.Second)
	// to is the end of the second of q.To: the step that starts in it (a
	// query at a step boundary) has its first data.
	from, to := floorTo(q.From.Unix(), l.Step), q.To.Unix()+1
	if (to-from)/sec > 10*MaxPoints {
		return Result{}, fmt.Errorf("the range has more than %d steps of %v: use a larger step", 10*MaxPoints, l.Step)
	}
	res := Result{Signal: q.Signal, From: time.Unix(from, 0).UTC(), To: q.To.UTC(), StepSeconds: sec}
	store, err := e.storeOf(q, &res)
	if err != nil {
		return res, err
	}
	byTime, err := windows(store, l.Step, q.Signal, from, to, &res)
	if err != nil {
		return res, err
	}
	start, pending := e.pending(l, q.Signal, now)
	if start >= from && start < to {
		w := byTime[start]
		w.Add(pending)
		byTime[start] = w
	}
	var total stats.Window
	res.Points = make([]stats.Point, 0, (to-from)/sec+1)
	for t := from; t < to; t += sec {
		w := byTime[t]
		res.Points = append(res.Points, w.Point(t))
		total.Add(w)
	}
	res.Totals = totalsOf(total)
	res.Top, err = e.tops(store, q, &res)
	if err != nil {
		return res, err
	}
	res.HistoryFrom = historyFrom(store, l.Step)
	return res, nil
}

// ErrInstance is returned for a query of one instance in a store of
// one process, or of an unknown instance.
var ErrInstance = errors.New("no stats history of this instance")

// storeOf is the store of the query: one instance of a store of many.
func (e *Engine) storeOf(q Query, res *Result) (storage.History, error) {
	m, ok := e.store.(Many)
	if !ok {
		if q.Instance != "" {
			return nil, fmt.Errorf("%w: %s (this process keeps only its own)", ErrInstance, q.Instance)
		}
		return e.store, nil
	}
	ids, err := m.Instances()
	if err != nil && len(ids) == 0 {
		return nil, err
	}
	if q.Instance == "" {
		res.Instances = ids
		return m, nil
	}
	if !slices.Contains(ids, q.Instance) {
		return nil, fmt.Errorf("%w: %s", ErrInstance, q.Instance)
	}
	res.Instances = []string{q.Instance}
	return m.For(q.Instance), nil
}

// windows reads the stored steps of one signal, by start time. Rows with
// the same time (of many processes) are summed. The processes that a
// partial read missed go to res.Missing.
func windows(
	store storage.History, step time.Duration, sig model.Signal, from, to int64, res *Result,
) (map[int64]stats.Window, error) {
	rows, err := readRows(store, step, time.Unix(from, 0), time.Unix(to, 0), res)
	if err != nil {
		return nil, err
	}
	byTime := map[int64]stats.Window{}
	for _, r := range rows {
		if sr := signalRow(r, sig); sr != nil {
			w := byTime[r.Time.Unix()]
			w.Add(sr.Window)
			byTime[r.Time.Unix()] = w
		}
	}
	return byTime, nil
}

// readRows reads the rows of a range; a partial read is no error, its
// missing processes go to res.Missing.
func readRows(
	store storage.History, step time.Duration, from, to time.Time, res *Result,
) ([]storage.HistoryRow, error) {
	rows, err := store.Read(step, from, to)
	if pe, ok := errors.AsType[*storage.PartialError](err); ok {
		for _, id := range pe.Missing {
			if !slices.Contains(res.Missing, id) {
				res.Missing = append(res.Missing, id)
			}
		}
		return rows, nil
	}
	return rows, err
}

// historyFrom is the time of the oldest stored step of a level.
func historyFrom(store storage.History, step time.Duration) time.Time {
	us, err := store.Usage()
	if err != nil && len(us) == 0 {
		return time.Time{}
	}
	for _, u := range us {
		if u.Step == step {
			return u.From
		}
	}
	return time.Time{}
}

func totalsOf(w stats.Window) Totals {
	t := Totals{
		Requests: w.Requests, Items: w.Items, Bytes: w.Bytes, Errors: w.Errors, Rejected: w.Rejected,
		Failed: w.Failed, Samples: w.Samples, SpanDuration: stats.PercentilesOf(w.Duration),
		Destinations: w.Dests, Events: w.Events,
	}
	if p := stats.PercentilesOf(w.Latency); p != nil {
		t.LatencyP95Ms = &p.P95Ms
	}
	if t.Destinations == nil {
		t.Destinations = []stats.DestFailed{}
	}
	if t.Events == nil {
		t.Events = []stats.Event{}
	}
	return t
}

func signalRow(r storage.HistoryRow, sig model.Signal) *SignalRow {
	var row Row
	if json.Unmarshal(r.Data, &row) != nil {
		return nil
	}
	return row.Signals[sig]
}

// pending is the step of level l in progress for the signal: its start,
// and the sums of the base steps added so far plus the seconds since the
// last base step.
func (e *Engine) pending(l Level, sig model.Signal, now time.Time) (int64, stats.Window) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.pendingLocked(l, sig, now)
}

func (e *Engine) pendingLocked(l Level, sig model.Signal, now time.Time) (int64, stats.Window) {
	w := e.reg.Get(sig).Window(max(e.last, e.cleared), now.Unix()+1)
	start := floorTo(e.last, l.Step)
	for _, a := range e.acc {
		if a.level == l {
			if aw := a.win[sig]; aw != nil && a.start == start {
				w.Add(*aw)
			}
		}
	}
	return start, w
}

// tops sums the top lists of the first level that keeps them, over the
// hours of the range, with the hour in progress.
func (e *Engine) tops(store storage.History, q Query, res *Result) (map[string][]stats.Count, error) {
	out := map[string][]stats.Count{}
	i := slices.IndexFunc(e.levels, func(l Level) bool { return l.Step >= TopStep })
	if i < 1 { // the first level keeps no lists
		return out, nil
	}
	l := e.levels[i]
	sum := newSummer(e.srcs)
	rows, err := readRows(store, l.Step, time.Unix(floorTo(q.From.Unix(), l.Step), 0), q.To, res)
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		if sr := signalRow(r, q.Signal); sr != nil {
			for dim, list := range sr.Top {
				for _, c := range list {
					sum.add(dim, c.Key, c.Count)
				}
			}
		}
	}
	// The hour in progress, and what the lists counted since the last tick.
	e.mu.Lock()
	sum.addAll(e.topsOf(l)[q.Signal])
	sum.addAll(diff(e.readTops(), e.prev, e.srcs)[q.Signal])
	e.mu.Unlock()
	return sum.lists(q.Top), nil
}

// summer adds top-list counts: counters add up, gauges keep the maximum.
type summer struct {
	gauge map[string]bool
	sum   map[string]map[string]uint64
}

func newSummer(srcs []TopSource) summer {
	s := summer{gauge: map[string]bool{}, sum: map[string]map[string]uint64{}}
	for _, src := range srcs {
		s.gauge[src.Dim] = src.Gauge
	}
	return s
}

func (s summer) addAll(dims map[string]map[string]uint64) {
	for dim, m := range dims {
		for k, v := range m {
			s.add(dim, k, v)
		}
	}
}

// lists are the n largest keys of each list.
func (s summer) lists(n int) map[string][]stats.Count {
	out := map[string][]stats.Count{}
	for dim, m := range s.sum {
		out[dim] = topN(m, n)
	}
	return out
}

func (s summer) add(dim, k string, v uint64) {
	if s.sum[dim] == nil {
		s.sum[dim] = map[string]uint64{}
	}
	if s.gauge[dim] {
		s.sum[dim][k] = max(s.sum[dim][k], v)
	} else {
		s.sum[dim][k] += v
	}
}

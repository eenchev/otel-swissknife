// Package history keeps the statistics for a long time, after the raw
// items expire. Each minute it sums the per-second stats of each signal
// into a row of the smallest step (for example 1m). It adds those rows
// into the rows of the larger steps (for example 1h). The larger steps
// also keep the top lists (services, names, flows). The rows go to a
// storage.History, and each step keeps its rows for its own time.
package history

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// Level is one step of the history and how long it keeps its rows.
type Level struct {
	Step time.Duration
	Keep time.Duration
}

// TopStep is the smallest step that keeps the top lists.
const TopStep = time.Hour

// maxTopKeys caps the keys of one top list while a step fills up; the
// other keys count as "(other)".
const maxTopKeys = 2000

// maxUnsaved caps the rows of one step that wait for the store: 6 h of a
// step of 1m.
const maxUnsaved = 360

const otherKey = "(other)"

// TopSource is one top list of each signal.
type TopSource struct {
	// Dim names the list, for example "service".
	Dim string
	// Gauge: the values are levels (for example series per metric), not
	// counters. The history keeps the highest value of the step.
	Gauge bool
	// Read returns the values now: counters since the start (or a reset),
	// or levels.
	Read func(model.Signal) map[string]uint64
}

// SignalRow is the row of one signal: the sums of the step and, on steps
// of TopStep or more, the top lists.
type SignalRow struct {
	stats.Window
	Top map[string][]stats.Count `json:"top,omitempty"`
}

// Row is the stored row of one step: a SignalRow for each signal that had
// data.
type Row struct {
	Signals map[model.Signal]*SignalRow `json:"signals"`
}

// tops are top-list values: signal, then dimension, then key.
type tops map[model.Signal]map[string]map[string]uint64

// accum is the row of a larger step while it fills up.
type accum struct {
	level Level
	start int64 // Unix seconds; 0 before the first row
	win   map[model.Signal]*stats.Window
	top   tops // nil when the level keeps no top lists
}

// Engine writes the history.
type Engine struct {
	reg    *stats.Registry
	store  storage.History
	levels []Level // the smallest step first
	topN   int
	srcs   []TopSource

	mu   sync.Mutex
	last int64    // the end of the last base step summed (Unix seconds)
	acc  []*accum // the levels after the first
	prev tops     // the counters at the last tick
	// cleared is the first second after the last removal.
	cleared int64
	// unsaved are the rows of each step whose write failed: the next write
	// of the step has them too.
	unsaved map[time.Duration][]storage.HistoryRow
	// writes and failed count the row writes.
	writes, failed atomic.Uint64
}

// New makes an engine. levels must be sorted by step, each step a
// multiple of the step before; the first step is 1m to 5m.
func New(reg *stats.Registry, store storage.History, levels []Level, topN int, srcs ...TopSource) (*Engine, error) {
	if err := Validate(levels); err != nil {
		return nil, err
	}
	e := &Engine{
		reg: reg, store: store, levels: levels, topN: topN, srcs: srcs, prev: tops{},
		unsaved: map[time.Duration][]storage.HistoryRow{},
	}
	for _, l := range levels[1:] {
		e.acc = append(e.acc, newAccum(l))
	}
	return e, nil
}

// Validate checks the levels.
func Validate(levels []Level) error {
	if len(levels) == 0 {
		return errors.New("storage.stats.resolutions: at least one is needed")
	}
	var prev time.Duration
	for i, l := range levels {
		switch {
		case l.Step%time.Minute != 0 || l.Step <= 0:
			return fmt.Errorf("storage.stats.resolutions[%d].step %v: must be whole minutes", i, l.Step)
		case l.Keep < l.Step:
			return fmt.Errorf("storage.stats.resolutions[%d].keep %v: must be at least the step", i, l.Keep)
		case i == 0 && l.Step > 5*time.Minute:
			return fmt.Errorf("storage.stats.resolutions[0].step %v: must be 5m or less (the per-second stats last 5m)", l.Step)
		case i > 0 && !multipleOf(l.Step, prev):
			return fmt.Errorf("storage.stats.resolutions[%d].step %v: must be a larger multiple of %v", i, l.Step, prev)
		}
		prev = l.Step
	}
	return nil
}

// multipleOf reports whether step is a larger multiple of prev.
func multipleOf(step, prev time.Duration) bool {
	return step > prev && step%prev == 0
}

func newAccum(l Level) *accum {
	a := &accum{level: l, win: map[model.Signal]*stats.Window{}}
	if l.Step >= TopStep {
		a.top = tops{}
	}
	return a
}

func floorTo(t int64, step time.Duration) int64 {
	s := int64(step / time.Second)
	return t - ((t%s)+s)%s
}

func (e *Engine) base() time.Duration { return e.levels[0].Step }

// Start sets the first step. After a restart, it fills the larger steps
// from the stored rows of the first step: the steps in progress, and those
// that ended while the process was stopped.
func (e *Engine) Start(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.last = floorTo(now.Unix(), e.base())
	e.prev = e.readTops()
	if _, ok := e.store.(Many); ok {
		return // the store reads the steps in progress of its processes
	}
	for _, a := range e.acc {
		if err := e.resume(a, now); err != nil {
			slog.Warn("stats history: reading the rows of the steps before the start", "step", a.level.Step, "err", err)
		}
	}
}

// resume fills a from the rows of the first step after the last stored row
// of a, and writes the steps that ended.
func (e *Engine) resume(a *accum, now time.Time) error {
	step := int64(a.level.Step / time.Second)
	cur := floorTo(now.Unix(), a.level.Step)
	a.start = cur
	// The first step that has all its rows of the smallest step.
	from := min(cur, floorTo(now.Add(-e.levels[0].Keep).Unix(), a.level.Step)+step)
	done, err := e.store.Read(a.level.Step, time.Unix(from, 0), now)
	if err != nil {
		return err
	}
	if n := len(done); n > 0 {
		from = min(cur, done[n-1].Time.Unix()+step)
	}
	rows, err := e.store.Read(e.base(), time.Unix(from, 0), now)
	if err != nil {
		return err
	}
	a.start = from
	for _, r := range rows {
		var row Row
		if json.Unmarshal(r.Data, &row) != nil {
			continue
		}
		e.moveTo(a, floorTo(r.Time.Unix(), a.level.Step))
		a.add(row.Signals)
	}
	e.moveTo(a, cur)
	return nil
}

// moveTo writes the row of a when its step is not the one at start.
func (e *Engine) moveTo(a *accum, start int64) {
	if start != a.start {
		e.flush(a)
		a.start = start
	}
}

func (a *accum) add(sigs map[model.Signal]*SignalRow) {
	for sig, r := range sigs {
		w := a.win[sig]
		if w == nil {
			w = &stats.Window{}
			a.win[sig] = w
		}
		w.Add(r.Window)
	}
}

// Tick writes the rows of the steps that ended before now. Call it
// about once a minute; it is cheap when no step ended.
func (e *Engine) Tick(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	end := floorTo(now.Unix(), e.base()) // the steps before end are complete
	if e.last+int64(e.base()/time.Second) > end {
		return
	}
	delta := e.topDelta()
	for t := e.last; t+int64(e.base()/time.Second) <= end; t += int64(e.base() / time.Second) {
		sigs := e.window(t, t+int64(e.base()/time.Second))
		e.write(e.base(), t, sigs)
		for _, a := range e.acc {
			e.step(a, t, sigs, delta)
		}
		delta = nil // the top lists count once
		e.last = t + int64(e.base()/time.Second)
	}
	for _, l := range e.levels {
		if err := e.store.Prune(l.Step, now.Add(-l.Keep)); err != nil {
			slog.Warn("stats history: prune", "step", l.Step, "err", err)
		}
	}
}

// window is the row of each signal with data in [from, to).
func (e *Engine) window(from, to int64) map[model.Signal]*SignalRow {
	out := map[model.Signal]*SignalRow{}
	for _, sig := range model.AllSignals {
		w := e.reg.Get(sig).Window(max(from, e.cleared), to)
		if !w.Empty() {
			out[sig] = &SignalRow{Window: w}
		}
	}
	return out
}

// step adds the base row at t to the larger step, and writes the larger
// row when its step ends.
func (e *Engine) step(a *accum, t int64, sigs map[model.Signal]*SignalRow, delta tops) {
	e.moveTo(a, floorTo(t, a.level.Step))
	a.add(sigs)
	a.addTop(delta, e.srcs)
	if t+int64(e.base()/time.Second) >= a.start+int64(a.level.Step/time.Second) {
		e.flush(a)
		a.start += int64(a.level.Step / time.Second)
	}
}

func (a *accum) addTop(delta tops, srcs []TopSource) {
	if a.top == nil {
		return
	}
	for sig, dims := range delta {
		if a.top[sig] == nil {
			a.top[sig] = map[string]map[string]uint64{}
		}
		for _, src := range srcs {
			vals := dims[src.Dim]
			if len(vals) == 0 {
				continue
			}
			m := a.top[sig][src.Dim]
			if m == nil {
				m = map[string]uint64{}
				a.top[sig][src.Dim] = m
			}
			for k, v := range vals {
				if _, ok := m[k]; !ok && len(m) >= maxTopKeys {
					k = otherKey
				}
				if src.Gauge {
					m[k] = max(m[k], v)
				} else {
					m[k] += v
				}
			}
		}
	}
}

// flush writes the row of a larger step and empties it.
func (e *Engine) flush(a *accum) {
	if a.start == 0 {
		return
	}
	sigs := map[model.Signal]*SignalRow{}
	for sig, w := range a.win {
		sigs[sig] = &SignalRow{Window: *w}
	}
	for sig, dims := range a.top {
		r := sigs[sig]
		if r == nil {
			r = &SignalRow{}
			sigs[sig] = r
		}
		r.Top = map[string][]stats.Count{}
		for dim, m := range dims {
			r.Top[dim] = topN(m, e.topN)
		}
	}
	e.write(a.level.Step, a.start, sigs)
	a.win = map[model.Signal]*stats.Window{}
	if a.top != nil {
		a.top = tops{}
	}
}

func (e *Engine) write(step time.Duration, t int64, sigs map[model.Signal]*SignalRow) {
	if len(sigs) == 0 {
		return
	}
	rows := e.unsaved[step]
	data, err := json.Marshal(Row{Signals: sigs})
	if err == nil {
		rows = append(rows, storage.HistoryRow{Time: time.Unix(t, 0).UTC(), Data: data})
		err = e.store.Append(step, rows)
	}
	e.writes.Add(1)
	delete(e.unsaved, step)
	if err != nil {
		e.unsaved[step] = rows[max(0, len(rows)-maxUnsaved):]
		e.failed.Add(1)
		slog.Warn("stats history: write", "step", step, "err", err)
	}
}

// readTops reads all top lists now.
func (e *Engine) readTops() tops {
	out := tops{}
	for _, sig := range model.AllSignals {
		out[sig] = map[string]map[string]uint64{}
		for _, src := range e.srcs {
			out[sig][src.Dim] = src.Read(sig)
		}
	}
	return out
}

// topDelta is what each counter list counted since the last tick, and the
// levels of the gauge lists. It moves the last tick to now.
func (e *Engine) topDelta() tops {
	if len(e.acc) == 0 || len(e.srcs) == 0 {
		return nil
	}
	cur := e.readTops()
	d := diff(cur, e.prev, e.srcs)
	e.prev = cur
	return d
}

// diff is cur minus prev for the counter lists, and cur for the gauge
// lists. A counter lower than before (after a reset) counts from zero.
func diff(cur, prev tops, srcs []TopSource) tops {
	out := tops{}
	for sig, dims := range cur {
		out[sig] = map[string]map[string]uint64{}
		for _, src := range srcs {
			now, before := dims[src.Dim], prev[sig][src.Dim]
			d := map[string]uint64{}
			for k, v := range now {
				switch {
				case src.Gauge:
					d[k] = v
				case v > before[k]:
					d[k] = v - before[k]
				case v < before[k]:
					d[k] = v
				}
			}
			out[sig][src.Dim] = d
		}
	}
	return out
}

func topN(m map[string]uint64, n int) []stats.Count {
	out := make([]stats.Count, 0, len(m))
	for k, v := range m {
		out = append(out, stats.Count{Key: k, Count: v})
	}
	slices.SortFunc(out, func(a, b stats.Count) int {
		if a.Count != b.Count {
			if a.Count > b.Count {
				return -1
			}
			return 1
		}
		if a.Key < b.Key {
			return -1
		}
		if a.Key > b.Key {
			return 1
		}
		return 0
	})
	if n > 0 && len(out) > n {
		out = out[:n]
	}
	return out
}

// Clear removes the stored history, and what the steps in progress have
// from at (not after now) and before.
func (e *Engine) Clear(at time.Time) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cleared = min(at.Unix(), time.Now().Unix()) + 1
	e.prev = e.readTops()
	for i, a := range e.acc {
		start := a.start
		e.acc[i] = newAccum(a.level)
		e.acc[i].start = start
	}
	clear(e.unsaved)
	return e.store.Clear()
}

// Writes returns the row writes that worked and that failed.
func (e *Engine) Writes() (ok, failed uint64) {
	f := e.failed.Load()
	return e.writes.Load() - f, f
}

// Levels returns the levels, the smallest step first.
func (e *Engine) Levels() []Level { return slices.Clone(e.levels) }

// Usage tells what each level holds.
func (e *Engine) Usage() ([]LevelUsage, error) {
	us, err := e.store.Usage()
	out := make([]LevelUsage, 0, len(e.levels))
	for _, l := range e.levels {
		lu := LevelUsage{Step: Short(l.Step), Keep: Short(l.Keep), StepSeconds: int64(l.Step / time.Second)}
		for _, u := range us {
			if u.Step == l.Step {
				lu.Rows, lu.Bytes, lu.From = u.Rows, u.Bytes, u.From
			}
		}
		out = append(out, lu)
	}
	return out, err
}

// LevelUsage tells what one level of the history holds.
type LevelUsage struct {
	Step        string `json:"step"`
	StepSeconds int64  `json:"step_seconds"`
	Keep        string `json:"keep"`
	// Rows is -1 for the file and S3 stores: they do not read the segments
	// to count them.
	Rows  int       `json:"rows"`
	Bytes int64     `json:"bytes"`
	From  time.Time `json:"from,omitzero"`
}

// FlowKey is the key of a pipeline-map flow in the "flow" top list:
// service, sender and receiver, separated by " → ".
func FlowKey(service, agent, peer, transport string) string {
	sender := agent
	switch {
	case agent == "":
		sender = peer
	case peer != "":
		sender = agent + " @ " + peer
	}
	if sender == "" {
		sender = "(unknown sender)"
	}
	if service == "" {
		service = "(no service)"
	}
	return service + " → " + sender + " → " + transport
}

// Short writes a duration as whole days, hours or minutes when it is one:
// 7d, 1h, 5m.
func Short(d time.Duration) string {
	for _, u := range []struct {
		unit time.Duration
		name string
	}{{24 * time.Hour, "d"}, {time.Hour, "h"}, {time.Minute, "m"}} {
		if d > 0 && d%u.unit == 0 {
			return strconv.FormatInt(int64(d/u.unit), 10) + u.name
		}
	}
	return d.String()
}

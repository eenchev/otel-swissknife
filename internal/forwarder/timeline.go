package forwarder

import (
	"time"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// SetStats makes every destination report its answers and its events
// (down, up, faults on or off) to the signal stats.
func (m *Manager) SetStats(r *stats.Registry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stats = r
	for _, d := range m.dests {
		d.stats.Store(r)
	}
}

// attachLocked gives a new destination the manager's settings and tells
// the stats when its faults turn on, change or turn off. old is nil for a
// new one; a replacement keeps its down state.
func (m *Manager) attachLocked(d, old *Destination) {
	d.setHists(m.hists)
	d.stats.Store(m.stats)
	if old != nil {
		d.down.Store(old.down.Load())
	}
	if m.stats == nil {
		return
	}
	was := old != nil && old.cfg.Faults.Active()
	switch is := d.cfg.Faults.Active(); {
	case is && !was:
		m.stats.Event(stats.EventFaultOn, "faults on: "+d.cfg.Name, d.cfg.Signals...)
	case is && *old.cfg.Faults != *d.cfg.Faults:
		m.stats.Event(stats.EventFaultOn, "faults changed: "+d.cfg.Name, d.cfg.Signals...)
	case was && !is:
		m.stats.Event(stats.EventFaultOff, "faults off: "+d.cfg.Name, d.cfg.Signals...)
	}
}

// report tells the stats the final answer for one payload, and marks the
// destination down at its first failure and up at its next success. A
// destination that stops (it was changed or removed) reports nothing: its
// sends fail only because they are cut off.
func (d *Destination) report(p *Payload, out Outcome) {
	r := d.stats.Load()
	if r == nil || d.ctx.Err() != nil {
		return
	}
	ok := out.State == flow.StateOK || out.State == flow.StatePartial
	failed := out.Rejected
	if !ok {
		failed = int64(p.Items)
	}
	r.Get(p.Signal).Sent(d.cfg.Name, int64(p.Items), failed, time.Duration(out.LatencyMs*float64(time.Millisecond)))
	switch {
	case !ok && !d.down.Swap(true):
		r.Event(stats.EventDown, d.cfg.Name+" down: "+out.Error, d.cfg.Signals...)
	case ok && d.down.Swap(false):
		r.Event(stats.EventUp, d.cfg.Name+" up", d.cfg.Signals...)
	}
}

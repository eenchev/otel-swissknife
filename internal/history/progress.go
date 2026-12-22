package history

import (
	"encoding/json"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// Progress is the row of a step in progress, as the store gets it when the
// step ends. An ingestor shows it to Main in its live record
// (docs/cluster.md#cluster-stats-history).
type Progress struct {
	StepSeconds int64           `json:"step_seconds"`
	Start       time.Time       `json:"start"`
	Row         json.RawMessage `json:"row"`
}

// Is tells whether p is a row of step.
func (p Progress) Is(step time.Duration) bool { return p.StepSeconds == int64(step/time.Second) }

// StoreRow is the row as the store would have it.
func (p Progress) StoreRow() storage.HistoryRow {
	return storage.HistoryRow{Time: p.Start.UTC(), Data: p.Row}
}

// Progress returns the step in progress of each level that has data.
func (e *Engine) Progress(now time.Time) []Progress {
	e.mu.Lock()
	defer e.mu.Unlock()
	since := diff(e.readTops(), e.prev, e.srcs)
	var out []Progress
	for _, l := range e.levels {
		row := Row{Signals: map[model.Signal]*SignalRow{}}
		start := floorTo(e.last, l.Step)
		for _, sig := range model.AllSignals {
			_, w := e.pendingLocked(l, sig, now)
			if w.Empty() {
				continue
			}
			sr := &SignalRow{Window: w}
			if top := e.topsOf(l); top != nil {
				sum := newSummer(e.srcs)
				sum.addAll(top[sig])
				sum.addAll(since[sig])
				sr.Top = sum.lists(e.topN)
			}
			row.Signals[sig] = sr
		}
		if len(row.Signals) == 0 {
			continue
		}
		if b, err := json.Marshal(row); err == nil {
			out = append(out, Progress{StepSeconds: int64(l.Step / time.Second), Start: time.Unix(start, 0).UTC(), Row: b})
		}
	}
	return out
}

// topsOf are the top lists of the step in progress of l; nil when the
// level keeps none.
func (e *Engine) topsOf(l Level) tops {
	for _, a := range e.acc {
		if a.level == l {
			return a.top
		}
	}
	return nil
}

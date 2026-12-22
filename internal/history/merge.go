package history

import (
	"encoding/json"
	"log/slog"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// SeriesDim is the top list with the series of each metric: a gauge.
const SeriesDim = "metric_series"

// MergeRows sums the rows that have the same time, as a query does: the
// result has one row for each time, in the order of the first ones. Main
// keeps the closed steps of all ingestors this way.
func MergeRows(rows []storage.HistoryRow) []storage.HistoryRow {
	type sums struct {
		win map[model.Signal]*SignalRow
		top map[model.Signal]summer
	}
	var times []time.Time
	byTime := map[int64]sums{}
	for _, r := range rows {
		var row Row
		if json.Unmarshal(r.Data, &row) != nil {
			continue // as a query does
		}
		s, ok := byTime[r.Time.Unix()]
		if !ok {
			s = sums{map[model.Signal]*SignalRow{}, map[model.Signal]summer{}}
			byTime[r.Time.Unix()] = s
			times = append(times, r.Time)
		}
		for sig, sr := range row.Signals {
			if sr == nil {
				continue
			}
			if s.win[sig] == nil {
				s.win[sig], s.top[sig] = &SignalRow{}, newSummer([]TopSource{{Dim: SeriesDim, Gauge: true}})
			}
			s.win[sig].Add(sr.Window)
			for dim, list := range sr.Top {
				for _, c := range list {
					s.top[sig].add(dim, c.Key, c.Count)
				}
			}
		}
	}
	out := make([]storage.HistoryRow, 0, len(times))
	for _, t := range times {
		s := byTime[t.Unix()]
		for sig, sr := range s.win {
			if len(s.top[sig].sum) > 0 {
				sr.Top = s.top[sig].lists(0)
			}
		}
		b, err := json.Marshal(Row{Signals: s.win})
		if err != nil { // a row that was read can be written
			slog.Warn("stats history: merge", "err", err)
			continue
		}
		out = append(out, storage.HistoryRow{Time: t, Data: b})
	}
	return out
}

package cardinality

import (
	"encoding/binary"
	"maps"
	"slices"
	"time"

	"github.com/eenchev/otel-swissknife/internal/findings"
)

// MaxRows is the most metrics that New tracks.
const MaxRows = maxMetrics

// State is what a durable snapshot keeps of a tracker
// (docs/analyzer.md#durable-findings).
type State struct {
	Metrics map[string]MetricState `json:"metrics"`
	Dropped uint64                 `json:"dropped"`
	Since   time.Time              `json:"since"`
}

// MetricState is one metric of a State.
type MetricState struct {
	Type   string `json:"type"`
	Points uint64 `json:"points"`
	// Series are the series hashes, 8 bytes each, little endian.
	Series       []byte     `json:"series"`
	SeriesCapped bool       `json:"series_capped,omitempty"`
	Keys         []KeyState `json:"keys"`
	LastSeen     time.Time  `json:"last_seen"`
}

// KeyState is one attribute key of a MetricState.
type KeyState struct {
	Key      string            `json:"key"`
	Resource bool              `json:"resource,omitempty"`
	Values   map[string]uint64 `json:"values"`
	Capped   bool              `json:"capped,omitempty"`
}

// State returns a copy of the state.
func (t *Tracker) State() State {
	t.mu.Lock()
	defer t.mu.Unlock()
	st := State{Metrics: make(map[string]MetricState, len(t.metrics)), Dropped: t.dropped, Since: t.since}
	for name, m := range t.metrics {
		ms := MetricState{
			Type: m.typ, Points: m.points, Series: packSeries(m.series),
			SeriesCapped: m.seriesCapped, LastSeen: m.lastSeen, Keys: make([]KeyState, 0, len(m.keys)),
		}
		for id, k := range m.keys {
			ms.Keys = append(ms.Keys, KeyState{
				Key: id.name, Resource: id.resource, Values: k.values.Map(), Capped: k.capped,
			})
		}
		st.Metrics[name] = ms
	}
	return st
}

// Restore replaces the state with st. Metrics over the limits count as
// dropped.
func (t *Tracker) Restore(st State) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.metrics, t.dropped, t.since = map[string]*metric{}, st.Dropped, st.Since
	for _, name := range slices.Sorted(maps.Keys(st.Metrics)) {
		ms := st.Metrics[name]
		if len(t.metrics) >= t.rows {
			t.dropped += ms.Points
			continue
		}
		m := &metric{
			typ: ms.Type, points: ms.Points, seriesCapped: ms.SeriesCapped, lastSeen: ms.LastSeen,
			series: make(map[uint64]struct{}, min(len(ms.Series)/8, maxSeries)), keys: map[keyID]*keyStat{},
		}
		n := len(ms.Series) / 8
		for i := range min(n, maxSeries) {
			m.series[binary.LittleEndian.Uint64(ms.Series[8*i:])] = struct{}{}
		}
		m.seriesCapped = m.seriesCapped || n > maxSeries
		for _, k := range ms.Keys[:min(len(ms.Keys), maxKeys)] {
			m.keys[keyID{k.Key, k.Resource}] = &keyStat{values: findings.CountsOf(k.Values), capped: k.Capped}
		}
		t.metrics[name] = m
	}
}

// Usage tells how full the metric table is. Overflow is the dropped data
// points.
func (t *Tracker) Usage() findings.Usage {
	t.mu.Lock()
	defer t.mu.Unlock()
	return findings.Usage{Rows: len(t.metrics), Cap: t.rows, Overflow: t.dropped}
}

func packSeries(set map[uint64]struct{}) []byte {
	out := make([]byte, 0, 8*len(set))
	for h := range set {
		out = binary.LittleEndian.AppendUint64(out, h)
	}
	return out
}

package cardinality

import (
	"reflect"
	"strconv"
	"testing"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"

	"github.com/eenchev/otel-swissknife/internal/findings"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// Two trackers that saw a part of the data together give the counts of one
// tracker that saw all.
func TestMergeTrackers(t *testing.T) {
	all, parts := New(), []*Tracker{New(), New()}
	for i := range 30 {
		item := func(tr *Tracker) {
			s := tr.Begin()
			s.Item(&model.View{
				Signal: model.Metrics, Name: []string{"requests", "queue"}[i%2], Type: "gauge",
				Resource: testutil.Resource("shop"), Attrs: []*commonpb.KeyValue{testutil.Int("pod", int64(i%20))},
			})
			s.Done()
		}
		item(all)
		item(parts[i/2%2])
	}
	got := MergeTrackers(parts)
	for _, name := range []string{"requests", "queue"} {
		w, _ := all.Detail(name)
		g, ok := got.Detail(name)
		w.LastSeen, g.LastSeen = time.Time{}, time.Time{}
		if !ok || w.Series != 10 || !reflect.DeepEqual(g, w) {
			t.Errorf("%s: got %+v, want %+v", name, g, w)
		}
	}
	if o := MergeTrackers(nil).Overview(); len(o.Metrics) != 0 {
		t.Errorf("no trackers: %+v", o)
	}
}

// The merged tracker has the limits of one tracker, and tells it.
func TestMergeTrackersLimits(t *testing.T) {
	tracker := func(from int) *Tracker {
		m := &metric{typ: "sum", points: 1, series: map[uint64]struct{}{}, keys: map[keyID]*keyStat{}}
		vals := map[string]uint64{}
		for i := range maxSeries * 2 / 3 {
			m.series[uint64(from+i)] = struct{}{}
			if i < maxValues*2/3 {
				vals[strconv.Itoa(from+i)] = 1
			}
		}
		for i := range maxKeys * 2 / 3 {
			m.keys[keyID{name: strconv.Itoa(from + i)}] = &keyStat{}
		}
		m.keys[keyID{name: "pod"}] = &keyStat{values: findings.CountsOf(vals)}
		tr := New()
		for i := range maxMetrics * 2 / 3 {
			tr.metrics[strconv.Itoa(from+i)] = &metric{points: 2}
		}
		tr.metrics["a"] = m
		return tr
	}
	got := MergeTrackers([]*Tracker{tracker(0), tracker(1_000_000)})
	m := got.metrics["a"]
	if len(m.series) != maxSeries || !m.seriesCapped || len(m.keys) != maxKeys {
		t.Errorf("%d series (capped %v), %d keys", len(m.series), m.seriesCapped, len(m.keys))
	}
	if k := m.keys[keyID{name: "pod"}]; k.values.Len() != maxValues || !k.capped {
		t.Errorf("%d values, capped %v", k.values.Len(), k.capped)
	}
	if len(got.metrics) != maxMetrics || got.dropped == 0 {
		t.Errorf("%d metrics, %d points dropped", len(got.metrics), got.dropped)
	}
}

func TestMergeOverviews(t *testing.T) {
	o := MergeOverviews([]Overview{
		{Dropped: 1, Since: time.Unix(5, 0), Metrics: []Metric{{Name: "m", Points: 2, Series: 3}, {Name: "n", Series: 1}}},
		{Since: time.Unix(2, 0), Metrics: []Metric{{Name: "m", Points: 4, Series: 2, SeriesCapped: true}}},
	})
	if o.Dropped != 1 || o.Since.Unix() != 2 || len(o.Metrics) != 2 {
		t.Fatalf("overview: %+v", o)
	}
	if m := o.Metrics[0]; m.Name != "m" || m.Points != 6 || m.Series != 3 || !m.SeriesCapped {
		t.Fatalf("metric: %+v", m)
	}
}

func TestMergeDetails(t *testing.T) {
	if _, ok := MergeDetails(nil); ok {
		t.Fatal("no details")
	}
	d, ok := MergeDetails([]Detail{
		{Metric: Metric{Name: "m", Points: 1}, Keys: []Attribute{{Key: "k", Distinct: 2, Top: []Value{{"a", 1}}}}},
		{Metric: Metric{Name: "m", Points: 2}, Keys: []Attribute{{Key: "k", Distinct: 1, Top: []Value{{"a", 2}, {"b", 1}}}, {Key: "r", Resource: true}}},
	})
	if !ok || d.Points != 3 || len(d.Keys) != 2 || d.Keys[0].Key != "k" || d.Keys[0].Distinct != 2 {
		t.Fatalf("detail: %+v", d)
	}
	if top := d.Keys[0].Top; len(top) != 2 || top[0] != (Value{"a", 3}) {
		t.Fatalf("top: %+v", top)
	}
}

package cardinality

import (
	"testing"
	"time"
)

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

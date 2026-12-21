package stats

import (
	"testing"
	"time"
)

func f64(v float64) *float64 { return &v }

func TestMergeDetails(t *testing.T) {
	early, late := time.Unix(100, 0), time.Unix(200, 0)
	a := Detail{
		Summary: Summary{
			Signal: "traces", ItemNoun: "spans", Requests: 2, Items: 10, RequestsPerSec: 1,
			RejectedBy: map[string]uint64{"decode": 1}, ByTransport: map[string]uint64{"grpc": 2}, LastSeen: &early,
		},
		History:      []Point{{Time: 1, Requests: 1, DurationP95Ms: 5}, {Time: 2, Requests: 1}},
		Names:        []Count{{"GET", 3}, {"POST", 1}},
		Types:        []Count{{"server", 2}},
		Events:       []Event{{Time: 5, Kind: "k", Text: "b"}},
		LatencyP95Ms: f64(10),
		SpanDuration: &Percentiles{P50Ms: 1, P95Ms: 2, P99Ms: 3},
		Destinations: []DestFailed{{Name: "bh", Items: 10, Failed: 1}},
	}
	b := Detail{
		Summary: Summary{
			Signal: "traces", ItemNoun: "spans", Requests: 3, Items: 5, RequestsPerSec: 2,
			ByTransport: map[string]uint64{"grpc": 1, "http": 2}, LastSeen: &late,
		},
		History:      []Point{{Time: 2, Requests: 4, DurationP95Ms: 9}, {Time: 3, Requests: 1}},
		Names:        []Count{{"POST", 5}},
		Events:       []Event{{Time: 1, Kind: "k", Text: "a"}},
		LatencyP95Ms: f64(7),
		SpanDuration: &Percentiles{P50Ms: 4, P95Ms: 1, P99Ms: 9},
		Destinations: []DestFailed{{Name: "bh", Items: 5}, {Name: "a", Items: 1}},
	}
	d := MergeDetails([]Detail{a, b}, 1)
	if d.Requests != 5 || d.Items != 15 || d.RequestsPerSec != 3 || d.Signal != "traces" {
		t.Fatalf("summary: %+v", d.Summary)
	}
	if d.ByTransport["grpc"] != 3 || d.ByTransport["http"] != 2 || d.RejectedBy["decode"] != 1 {
		t.Fatalf("maps: %+v", d.Summary)
	}
	if !d.LastSeen.Equal(late) {
		t.Fatalf("last seen: %v", d.LastSeen)
	}
	if len(d.History) != 3 || d.History[1].Requests != 5 || d.History[1].DurationP95Ms != 9 {
		t.Fatalf("history: %+v", d.History)
	}
	if len(d.Names) != 1 || d.Names[0] != (Count{"POST", 6}) {
		t.Fatalf("names: %+v", d.Names)
	}
	if len(d.Events) != 2 || d.Events[0].Text != "a" {
		t.Fatalf("events: %+v", d.Events)
	}
	if *d.LatencyP95Ms != 10 || *d.SpanDuration != (Percentiles{P50Ms: 4, P95Ms: 2, P99Ms: 9}) {
		t.Fatalf("percentiles: %v %+v", *d.LatencyP95Ms, *d.SpanDuration)
	}
	want := []DestFailed{{Name: "a", Items: 1}, {Name: "bh", Items: 15, Failed: 1}}
	if len(d.Destinations) != 2 || d.Destinations[0] != want[0] || d.Destinations[1] != want[1] {
		t.Fatalf("destinations: %+v", d.Destinations)
	}
}

func TestMergeDetailsEmpty(t *testing.T) {
	d := MergeDetails(nil, 5)
	if d.History == nil || d.Events == nil || d.Destinations == nil {
		t.Fatalf("empty lists must not be nil: %+v", d)
	}
	d = MergeDetails([]Detail{{}}, 5)
	if d.Events == nil || len(d.History) != 0 {
		t.Fatalf("one empty: %+v", d)
	}
}

func TestMergeHistoryWindow(t *testing.T) {
	d := MergeDetails([]Detail{
		{History: []Point{{Time: 1, Requests: 1}}},
		{History: []Point{{Time: 1 + historySeconds, Requests: 2}}},
	}, 0)
	if len(d.History) != 1 || d.History[0].Requests != 2 {
		t.Fatalf("the window ends at the newest point: %+v", d.History)
	}
}

func TestMergeAttributes(t *testing.T) {
	a := Attributes{
		Resource: []AttrKey{{Key: "service.name", Count: 2, Values: []Count{{"a", 2}}}},
		Item:     []AttrKey{{Key: "http.method", Count: 1, Values: []Count{{"GET", 1}}}},
	}
	b := Attributes{
		Resource: []AttrKey{{Key: "service.name", Count: 3, Values: []Count{{"a", 1}, {"b", 2}}}, {Key: "host", Count: 3}},
	}
	m := MergeAttributes([]Attributes{a, b})
	if len(m.Resource) != 2 || m.Resource[0].Key != "service.name" || m.Resource[0].Count != 5 {
		t.Fatalf("resource: %+v", m.Resource)
	}
	if m.Resource[0].Values[0] != (Count{"a", 3}) || m.Resource[1].Key != "host" {
		t.Fatalf("values: %+v", m.Resource)
	}
	if len(m.Item) != 1 || m.Item[0].Count != 1 {
		t.Fatalf("item: %+v", m.Item)
	}
}

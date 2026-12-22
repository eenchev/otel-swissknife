package pipemap

import (
	"testing"
	"time"
)

func TestMerge(t *testing.T) {
	f := Flow{Signal: "traces", Service: "a", Transport: "grpc", Items: 2, Requests: 1, Rate: 1, FirstSeen: time.Unix(5, 0)}
	g := f
	g.Items, g.Active, g.FirstSeen, g.LastSeen = 3, true, time.Unix(1, 0), time.Unix(9, 0)
	m := Merge([]Report{{Flows: []Flow{f}}, {Flows: []Flow{g}, Overflow: 1}})
	if len(m.Flows) != 1 || m.Overflow != 1 {
		t.Fatalf("report: %+v", m)
	}
	if r := m.Flows[0]; r.Items != 5 || r.Requests != 2 || r.Rate != 2 || !r.Active || r.FirstSeen.Unix() != 1 || r.LastSeen.Unix() != 9 {
		t.Fatalf("flow: %+v", r)
	}
	own := f
	own.NotForwarded = true
	if m := Merge([]Report{{Flows: []Flow{f, own}}, {Flows: []Flow{own}}}); len(m.Flows) != 2 || !m.Flows[0].NotForwarded || m.Flows[0].Items != 4 {
		t.Fatalf("a flow that is not forwarded: %+v", m.Flows)
	}
	ds := MergeDestinations([][]Destination{
		{{Name: "b", Health: "ok", SentItems: 1}, {Name: "a", Health: "idle"}},
		{{Name: "b", Health: "failing", SentItems: 2, FailedItems: 1}},
	})
	if len(ds) != 2 || ds[0].Name != "a" || ds[1].Health != "failing" || ds[1].SentItems != 3 || ds[1].FailedItems != 1 {
		t.Fatalf("destinations: %+v", ds)
	}
}

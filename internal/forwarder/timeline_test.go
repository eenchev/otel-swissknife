package forwarder

import (
	"testing"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

func kinds(r *stats.Registry) []string {
	events := r.Get(model.Traces).Detail(1).Events
	out := make([]string, 0, len(events))
	for _, e := range events {
		out = append(out, e.Kind)
	}
	return out
}

func TestTimelineEvents(t *testing.T) {
	m, err := NewManager("async", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	r := stats.NewRegistry()
	m.SetStats(r)
	faulty := config.Destination{Type: config.TypeBlackhole, Faults: &config.Faults{ErrorPercent: 10, ErrorCode: "internal"}}
	if _, err := m.Add(config.Destination{Name: "a", Type: config.TypeBlackhole}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Update("a", faulty); err != nil {
		t.Fatal(err)
	}
	faulty.Faults = &config.Faults{ErrorPercent: 20, ErrorCode: "internal"}
	if _, err := m.Update("a", faulty); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Update("a", config.Destination{Type: config.TypeBlackhole}); err != nil {
		t.Fatal(err)
	}
	d := m.dests["a"]
	p := &Payload{Signal: model.Traces, Items: 3}
	d.record(p, Outcome{Result: flow.Result{State: flow.StateError, Error: "boom", LatencyMs: 2}})
	d.record(p, Outcome{Result: flow.Result{State: flow.StateError, Error: "boom"}})
	d.record(p, Outcome{Result: flow.Result{State: flow.StatePartial, Rejected: 1}})
	got := kinds(r)
	want := []string{stats.EventFaultOn, stats.EventFaultOn, stats.EventFaultOff, stats.EventDown, stats.EventUp}
	if len(got) != len(want) {
		t.Fatalf("events %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("events %v, want %v", got, want)
		}
	}
	h := r.Get(model.Traces).Detail(1)
	if f := h.History[len(h.History)-1].Failed; f != 7 || h.LatencyP95Ms == nil {
		t.Errorf("failed %d, p95 %v", f, h.LatencyP95Ms)
	}
	if ds := h.Destinations; len(ds) != 1 || ds[0] != (stats.DestFailed{Name: "a", Items: 9, Failed: 7}) {
		t.Errorf("destinations %+v", ds)
	}
}

// A replacement keeps the down state, and a stopped destination reports
// nothing: its sends fail only because they are cut off.
func TestTimelineReplaceAndStop(t *testing.T) {
	m, err := NewManager("async", []config.Destination{{Name: "a", Type: config.TypeBlackhole}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	r := stats.NewRegistry()
	m.SetStats(r)
	p := &Payload{Signal: model.Traces, Items: 1}
	m.dests["a"].record(p, Outcome{Result: flow.Result{State: flow.StateError, Error: "boom"}})
	old := m.dests["a"]
	if _, err := m.Update("a", config.Destination{Type: config.TypeBlackhole}); err != nil {
		t.Fatal(err)
	}
	old.cancel()
	old.record(p, Outcome{Result: flow.Result{State: flow.StateError, Error: "cut off"}})
	m.dests["a"].record(p, Outcome{Result: flow.Result{State: flow.StateOK}})
	if got := kinds(r); len(got) != 2 || got[0] != stats.EventDown || got[1] != stats.EventUp {
		t.Errorf("events %v, want down, up", got)
	}
}

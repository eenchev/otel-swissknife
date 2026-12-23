package capture

import (
	"encoding/json"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// An item from the store has the headers and the answers of its request, as
// an item in memory has.
func TestRequestView(t *testing.T) {
	req := flow.NewRequest(model.Traces, "http", "", "", 10, 1)
	req.Headers = map[string]string{"tenant": "a"}
	req.Set("backend", flow.Result{State: flow.StateOK, Attempts: 2})
	live := &Record{Signal: model.Traces, Request: req}
	b, err := json.Marshal(live)
	if err != nil {
		t.Fatal(err)
	}
	var loaded, late, none Record
	for _, r := range []*Record{&loaded, &late} {
		if err := json.Unmarshal(b, r); err != nil {
			t.Fatal(err)
		}
	}
	late.loaded.delivery.Store(&flow.Delivery{Results: []flow.DestResult{
		{Destination: "backend", Result: flow.Result{State: flow.StateError, Attempts: 5}},
	}})
	for name, c := range map[string]struct {
		r        *Record
		attempts int
	}{"live": {live, 2}, "loaded": {&loaded, 2}, "later answer": {&late, 5}} {
		v, ok := c.r.RequestView()
		if !ok || v.Headers["tenant"] != "a" || v.Received.IsZero() || len(v.Results) != 1 || v.Results[0].Attempts != c.attempts {
			t.Errorf("%s: %v %+v", name, ok, v)
		}
	}
	if _, ok := none.RequestView(); ok {
		t.Error("an item without a request has one")
	}
}

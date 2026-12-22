package flow

import (
	"reflect"
	"slices"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/model"
)

func req(src *Source, items int) *Request {
	r := NewRequest(model.Traces, "grpc", "", "", 0, items)
	r.Source = src
	return r
}

// OnSettled runs once, after the last destination has its final result.
func TestOnSettled(t *testing.T) {
	n := 0
	r := req(nil, 1)
	r.Set("a", Result{State: StatePending})
	r.Set("b", Result{State: StatePending})
	r.OnSettled(func() { n++ })
	r.Set("a", Result{State: StateOK})
	r.Set("b", Result{State: StatePending, Error: "retrying"})
	if n != 0 {
		t.Fatal("settled while b is pending")
	}
	r.Set("b", Result{State: StateError})
	r.Set("b", Result{State: StateOK})
	if n != 1 {
		t.Fatalf("called %d times, want 1", n)
	}
	req(nil, 1).OnSettled(func() { n++ }) // no destination
	if n != 2 {
		t.Fatal("not called for a request without destinations")
	}
}

// A request that another process forwards is pending until its delivery;
// a second delivery replaces the first.
func TestDeliver(t *testing.T) {
	r := req(&Source{EventID: "e"}, 3)
	r.Await()
	if s := r.Overall(); s != StatePending {
		t.Fatalf("state %s, want pending", s)
	}
	two := 2
	r.Deliver(&Delivery{Forwarded: &two, Results: []DestResult{{"a", Result{State: StateError}}, {"b", Result{State: StateOK}}}})
	if v := r.View(); v.Status != StateError || *v.Forwarded != 2 || len(v.Results) != 2 {
		t.Fatalf("view %+v", v)
	}
	r.Deliver(&Delivery{Results: []DestResult{}})
	if v := r.View(); v.Status != StateNone || v.Forwarded != nil || len(v.Results) != 0 {
		t.Fatalf("view %+v", v)
	}
}

// The requests of one event give one outcome: the worst state of each
// destination, and the sum of the items.
func TestDeliveryOfSharedEvent(t *testing.T) {
	src := &Source{EventID: "e", Requests: 3}
	one := 1
	a, b, c := req(src, 5), req(src, 4), req(src, 2)
	a.Set("x", Result{State: StateDropped, Error: "queue full", Rejected: 1})
	b.Set("x", Result{State: StateOK, Attempts: 3})
	b.Set("y", Result{State: StatePartial, Rejected: 2})
	c.Set("y", Result{State: StateOK})
	b.Forwarded = &one
	if d := a.Delivery(); !d.More || d.Forwarded != nil || d.Overall() != StateError {
		t.Fatalf("first delivery %+v", d)
	}
	second := b.Delivery()
	d := c.Delivery()
	if !second.More || d.More || *d.Forwarded != 5+1+2 || len(d.Results) != 2 {
		t.Fatalf("last delivery %+v", d)
	}
	if x := d.Results[0]; x.State != StateDropped || x.Error != "queue full" || x.Attempts != 3 || x.Rejected != 1 {
		t.Errorf("x: %+v", x)
	}
	if y := d.Results[1]; y.State != StatePartial || y.Rejected != 2 {
		t.Errorf("y: %+v", y)
	}
}

// A delivery that waits for its write does not change when the next request
// of the event ends.
func TestDeliveryIsACopy(t *testing.T) {
	src := &Source{EventID: "e", Requests: 3}
	last := Delivery{}
	for i, state := range []string{StateOK, StatePartial, StateError} {
		r := req(src, 1)
		r.Set("x", Result{State: state, Rejected: 1})
		before := last
		want := slices.Clone(last.Results)
		last = r.Delivery()
		if !reflect.DeepEqual(before.Results, want) {
			t.Fatalf("request %d changed the delivery before it: %+v, want %+v", i, before.Results, want)
		}
		last.Results[0].Error = "cut by the caller"
	}
	if r := last.Results[0]; r.State != StateError || r.Rejected != 3 {
		t.Errorf("the last delivery is %+v", r)
	}
}

package stats

import (
	"slices"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
)

func TestTimeline(t *testing.T) {
	r := NewRegistry()
	s := r.Get(model.Logs)
	if d := s.Detail(1); len(d.Events) != 0 || d.LatencyP95Ms != nil {
		t.Fatalf("empty detail %+v %v", d.Events, d.LatencyP95Ms)
	}
	r.Event(EventReload, "config reloaded")
	r.Event(EventDown, "a down", model.Traces)
	for range 19 {
		s.Sent("a", 1, 0, 3*time.Millisecond) // (2.5, 5]
	}
	s.Sent("b", 4, 4, 2*time.Second) // (1000, 2500]
	s.Rejected("grpc", ReasonDecode)
	d := s.Detail(1)
	if len(d.Events) != 1 || d.Events[0].Kind != EventReload || d.Events[0].Text != "config reloaded" {
		t.Errorf("logs events %+v", d.Events)
	}
	if n := len(r.Get(model.Traces).Detail(1).Events); n != 2 {
		t.Errorf("traces events %d, want 2", n)
	}
	last := d.History[len(d.History)-1]
	if last.Failed != 4 || last.Rejected != 1 {
		t.Errorf("history %+v", last)
	}
	want := []DestFailed{{Name: "a", Items: 19}, {Name: "b", Items: 4, Failed: 4}}
	if !slices.Equal(d.Destinations, want) {
		t.Errorf("destinations %+v, want %+v", d.Destinations, want)
	}
	// Rank 19 of 20 is the last of 19 values in (2.5, 5].
	if d.LatencyP95Ms == nil || *d.LatencyP95Ms != 5 {
		t.Errorf("p95 %v", d.LatencyP95Ms)
	}
	s.Reset()
	if d := s.Detail(1); len(d.Events) != 0 || d.LatencyP95Ms != nil || len(d.Destinations) != 0 {
		t.Error("reset kept the timeline")
	}
}

func TestEventsCapped(t *testing.T) {
	r := NewRegistry()
	for range maxEvents + 5 {
		r.Event(EventUp, "x", model.Metrics)
	}
	if n := len(r.Get(model.Metrics).Detail(1).Events); n != maxEvents {
		t.Errorf("%d events", n)
	}
}

func TestQuantile(t *testing.T) {
	if len(latencyBoundsMs)+1 != latencyBuckets {
		t.Fatal("latencyBuckets does not match the bounds")
	}
	c := make([]uint64, latencyBuckets)
	c[latencyBuckets-1] = 3 // above every bound
	if q := quantile(c, 0.95); q == nil || *q != 60000 {
		t.Errorf("overflow %v", q)
	}
	c = make([]uint64, latencyBuckets)
	c[0] = 2
	if q := quantile(c, 0.5); q == nil || *q != 0.25 {
		t.Errorf("first bucket %v", q)
	}
}

// A destination with no sends in the window leaves the list.
func TestDestinationsAgeOut(t *testing.T) {
	s := NewRegistry().Get(model.Metrics)
	s.Sent("old", 2, 1, time.Millisecond)
	for i := range s.dests["old"] { // far outside the window
		s.dests["old"][i].sec = 1
	}
	if d := s.Detail(1); len(d.Destinations) != 0 {
		t.Errorf("destinations %+v", d.Destinations)
	}
	if _, ok := s.dests["old"]; ok {
		t.Error("old destination kept")
	}
}

package ingest

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
)

func TestDeliveryWire(t *testing.T) {
	zero := 0
	at := time.Unix(1700000000, 5)
	want := []flow.Delivery{
		{EventID: "a", Signal: model.Traces, Forwarded: &zero, Results: []flow.DestResult{}, More: true},
		{EventID: "b", Signal: model.Logs, Results: []flow.DestResult{{Destination: "x", Result: flow.Result{
			State: flow.StatePartial, Error: "bad", Code: "OK", Rejected: 2, Attempts: 3, LatencyMs: 1.5, At: at,
			Batch: &flow.Batch{ID: 7, Requests: 2, Items: 9, Bytes: 100},
		}}, {Destination: "y", Result: flow.Result{State: flow.StateOK}}}},
	}
	ev, err := Unmarshal((&Event{Version: Version, ID: "e", Deliveries: want}).Marshal())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ev.Deliveries, want) {
		t.Errorf("got  %+v\nwant %+v", ev.Deliveries, want)
	}
}

// fakeAppender keeps the deliveries by partition; block, when set, holds
// the writes until ctx ends.
type fakeAppender struct {
	mu    sync.Mutex
	got   map[int][]flow.Delivery
	calls int
	block bool
}

func (f *fakeAppender) AppendDeliveries(ctx context.Context, p int, ds []flow.Delivery) error {
	if f.block {
		<-ctx.Done()
		return errors.New("storage down")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got[p] = append(f.got[p], ds...)
	f.calls++
	return nil
}

func settled(id string, p int, errText string) *flow.Request {
	r := flow.NewRequest(model.Traces, "grpc", "", "", 0, 1)
	r.Source = &flow.Source{EventID: id, Partition: p}
	r.Set("x", flow.Result{State: flow.StateError, Error: errText})
	return r
}

// The deliveries of an interval go in one write for each partition, and
// Close writes the last ones.
func TestDeliveriesBatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := &fakeAppender{got: map[int][]flow.Delivery{}}
		d := NewDeliveries(app, time.Second)
		for range 10 {
			d.Watch(settled("a", 0, strings.Repeat("e", 5000)))
			d.Watch(settled("b", 1, ""))
		}
		time.Sleep(1100 * time.Millisecond)
		app.mu.Lock()
		if app.calls != 2 || len(app.got[0]) != 10 || len(app.got[1]) != 10 {
			t.Errorf("%d writes, %d and %d deliveries", app.calls, len(app.got[0]), len(app.got[1]))
		}
		if n := len(app.got[0][0].Results[0].Error); n > maxDeliveryError+5 {
			t.Errorf("an error text of %d bytes", n)
		}
		app.mu.Unlock()
		d.Watch(settled("c", 1, ""))
		d.Close(t.Context())
		if len(app.got[1]) != 11 {
			t.Error("Close did not write the last delivery")
		}
	})
}

// With a storage that does not answer, Watch never waits, the memory has a
// limit, the rest is dropped and counted, and Close ends in time.
func TestDeliveriesDropWhenFull(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := NewDeliveries(&fakeAppender{block: true}, time.Second)
		before := Stats.DeliveriesDropped.Load()
		start := time.Now()
		for range maxDeliveries + 10 {
			d.Watch(settled("a", 0, ""))
		}
		if time.Since(start) != 0 {
			t.Error("Watch waited")
		}
		if n := Stats.DeliveriesDropped.Load() - before; n != 10 {
			t.Errorf("%d dropped, want 10", n)
		}
		time.Sleep(1100 * time.Millisecond) // a write runs
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		d.Close(ctx)
		if n := Stats.DeliveriesDropped.Load() - before; n != maxDeliveries+10 {
			t.Errorf("%d dropped after Close, want all %d", n, maxDeliveries+10)
		}
	})
}

// A long error text is cut between two characters.
func TestDeliveryErrorCut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := NewDeliveries(&fakeAppender{block: true}, time.Hour)
		r := settled("a", 0, "")
		r.Set("main", flow.Result{State: flow.StateError, Error: "x" + strings.Repeat("é", maxDeliveryError)})
		d.add(r)
		got := d.waiting[0][0].Results
		if e := got[len(got)-1].Error; !utf8.ValidString(e) || len(e) < maxDeliveryError-1 || len(e) > maxDeliveryError+3 {
			t.Errorf("the error has %d bytes, valid: %v", len(e), utf8.ValidString(e))
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		d.Close(ctx)
	})
}

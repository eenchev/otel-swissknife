package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

// fakeSender answers each request with a result that names its
// destination, or with err.
type fakeSender struct {
	n   atomic.Int32
	err error
}

func (f *fakeSender) Send(_ context.Context, req compose.SendRequest) (*compose.Result, error) {
	f.n.Add(1)
	if f.err != nil {
		return nil, f.err
	}
	return &compose.Result{Target: req.Target.Destination, Items: 1}, nil
}

func TestRunnerRunsEachCommandOnce(t *testing.T) {
	st := store(t)
	c, err := NewCommands(st, "default")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	id, err := c.Submit(t.Context(), "ing-a", compose.SendRequest{Target: compose.Target{Destination: "backend"}}, now)
	if err != nil {
		t.Fatal(err)
	}
	old, _ := c.Submit(t.Context(), "ing-a", compose.SendRequest{}, now.Add(-2*CommandTTL))
	other, _ := c.Submit(t.Context(), "ing-b", compose.SendRequest{}, now)
	f := &fakeSender{}
	r := &Runner{C: c, Ingestor: "ing-a", Sender: f}
	for range 2 {
		if err := r.Step(t.Context(), now); err != nil {
			t.Fatal(err)
		}
	}
	if f.n.Load() != 1 {
		t.Fatalf("%d sends, want 1 (the old command and the one of ing-b are not run)", f.n.Load())
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	res, err := c.Wait(ctx, "ing-a", id, time.Millisecond)
	if err != nil || res.Result == nil || res.Result.Target != "backend" || res.Ingestor != "ing-a" {
		t.Fatalf("result %+v %v", res, err)
	}
	// Main removed its command; the ingestor removes its result later.
	if _, err := st.Head(t.Context(), "cmd/v1/default/ing-a/"+id+".json"); !errors.Is(err, objstore.ErrNotFound) {
		t.Errorf("command kept: %v", err)
	}
	if err := r.Step(t.Context(), now.Add(3*CommandTTL)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Head(t.Context(), "res/v1/default/ing-a/"+id+".json"); !errors.Is(err, objstore.ErrNotFound) {
		t.Errorf("result kept: %v", err)
	}
	short, cancel2 := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel2()
	if _, err := c.Wait(short, "ing-b", other, time.Millisecond); err == nil {
		t.Error("a command with no runner has a result")
	}
	if _, err := c.Wait(short, "ing-a", old, time.Millisecond); err == nil {
		t.Error("an old command was run")
	}
	if _, err := c.Submit(t.Context(), "../x", compose.SendRequest{}, now); err == nil {
		t.Error("a bad ingestor id was accepted")
	}
}

func TestRunnerReportsErrors(t *testing.T) {
	st := store(t)
	c, _ := NewCommands(st, "default")
	id, _ := c.Submit(t.Context(), "ing-a", compose.SendRequest{}, time.Now())
	r := &Runner{C: c, Ingestor: "ing-a", Sender: &fakeSender{err: errors.New("unknown destination")}}
	if err := r.Step(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	res, err := c.Wait(t.Context(), "ing-a", id, time.Millisecond)
	if err != nil || res.Error != "unknown destination" {
		t.Fatalf("result %+v %v", res, err)
	}
	// A command that cannot be read gets an error result.
	if _, err := st.Put(t.Context(), "cmd/v1/default/ing-a/1-bad.json", []byte("{")); err != nil {
		t.Fatal(err)
	}
	if err := r.Step(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	data, _, err := st.Get(t.Context(), "res/v1/default/ing-a/1-bad.json", 1<<20)
	if err != nil || !strings.Contains(string(data), "cannot be read") {
		t.Fatalf("bad command result %s %v", data, err)
	}
}

// publishUp publishes a running instance until the test ends.
func publishUp(t *testing.T, st objstore.Store, role, id string, d Details) {
	t.Helper()
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	p, err := registry.NewPublisher(st, registry.Status{
		Tenant: "default", Instance: id, Role: role, Boot: "b1", Started: time.Now(), State: registry.StateReady,
		Live: true, Ready: true, Details: b,
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close(context.Background()) })
	// Wait for the first write: a fixed sleep is too short under -race.
	reg, err := registry.NewRegistry(st, "default")
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		es, _, err := reg.Load(t.Context(), time.Now())
		if err == nil && slices.ContainsFunc(es, func(e registry.Entry) bool { return e.Instance == id }) {
			return
		}
	}
	t.Fatalf("the status of %s is not in the registry", id)
}

// Main sends through the running ingestor that has the destination.
func TestRemoteSend(t *testing.T) {
	st := store(t)
	ar, err := archive.Open(t.Context(), st, "default", 1)
	if err != nil {
		t.Fatal(err)
	}
	publishUp(t, st, "ingestor", "ing-a", Details{Ingestor: &IngestorDetails{Destinations: []Destination{{Name: "a"}}}})
	publishUp(t, st, "ingestor", "ing-b", Details{Ingestor: &IngestorDetails{Destinations: []Destination{{Name: "b"}}}})
	reg, _ := registry.NewRegistry(st, "default")
	c, _ := NewCommands(st, "default")
	m := &Remote{C: c, View: NewView(reg, ar, time.Millisecond), Poll: time.Millisecond}
	runners := map[string]*Runner{}
	for _, id := range []string{"ing-a", "ing-b"} {
		runners[id] = &Runner{C: c, Ingestor: id, Sender: &fakeSender{}, Poll: time.Millisecond}
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		go runners[id].Run(ctx)
	}
	res, err := m.Send(t.Context(), compose.SendRequest{Target: compose.Target{Destination: "b"}})
	if err != nil || res.Target != "b via ingestor ing-b" {
		t.Fatalf("result %+v %v", res, err)
	}
	if got := m.Results(); len(got) != 1 || got[0] != res {
		t.Errorf("results %+v", got)
	}
	if _, err := m.Send(t.Context(), compose.SendRequest{Target: compose.Target{Destination: "nope"}}); err == nil ||
		!strings.Contains(err.Error(), `"nope"`) {
		t.Errorf("unknown destination: %v", err)
	}
	if _, err := m.Send(t.Context(), compose.SendRequest{Route: "proxy"}); err != nil {
		t.Errorf("proxy route: %v", err)
	}
}

// Main sends to a boot that runs for the settle time first: a boot that
// just started (it can flap) gets the command only when no settled boot
// has the destination.
func TestPickSettledIngestor(t *testing.T) {
	now := time.Now()
	ing := func(id string, started time.Time, dests ...string) Instance {
		d := &IngestorDetails{}
		for _, n := range dests {
			d.Destinations = append(d.Destinations, Destination{Name: n})
		}
		e := registry.Entry{Health: registry.HealthUp}
		e.Instance, e.Started = id, started
		return Instance{Entry: e, Details: &Details{Ingestor: d}}
	}
	snap := &Snapshot{Instances: []Instance{
		ing("fresh", now.Add(-time.Second), "a", "b"),
		ing("old", now.Add(-time.Hour), "a"),
	}}
	settled := now.Add(-time.Minute)
	req := func(dest string) compose.SendRequest {
		var r compose.SendRequest
		r.Target.Destination = dest
		return r
	}
	for dest, want := range map[string]string{"a": "old", "b": "fresh"} {
		if got, err := pickIngestor(snap, req(dest), settled); err != nil || got != want {
			t.Errorf("%s: %s %v, want %s", dest, got, err, want)
		}
	}
	if _, err := pickIngestor(snap, req("c"), settled); err == nil {
		t.Error("no ingestor has c")
	}
}

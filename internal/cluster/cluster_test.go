package cluster

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/analyzer"
	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

func store(t *testing.T) objstore.Store {
	t.Helper()
	st, err := objstore.NewFile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestIngestorDetailsHaveNoSecrets(t *testing.T) {
	recv := []receiver.Status{
		{Kind: "grpc", Config: config.Listener{Listen: ":4317"}, Running: true, Address: "[::]:4317"},
		{Kind: "http"}, // off: left out
	}
	dests := []forwarder.Status{{
		Config: config.Destination{
			Name: "backend", Endpoint: "https://user:pw@backend:4318", Primary: true,
			Headers: map[string]string{"authorization": "Bearer abc"},
		},
		Health: "ok", SentRequests: 7,
	}}
	w := &archive.WriterStats{}
	w.Events.Add(5)
	d := IngestorOf(recv, dests, w)
	if len(d.Receivers) != 1 || d.Writer.Events != 5 || d.Destinations[0].SentRequests != 7 || !d.Destinations[0].Primary {
		t.Errorf("details %+v", d)
	}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"pw", "Bearer", "backend:4318", "authorization"} {
		if strings.Contains(string(b), bad) {
			t.Errorf("details have %q: %s", bad, b)
		}
	}
}

func TestAnalyzerDetails(t *testing.T) {
	ar, err := archive.Open(t.Context(), store(t), "default", 2)
	if err != nil {
		t.Fatal(err)
	}
	a := analyzer.New(ar, archive.Instance{ID: "ana-x", Boot: "b1"}, nil, analyzer.Config{})
	a.Step(t.Context(), time.Now())
	d := AnalyzerOf(a)
	if len(d.Leases) != 2 || d.Leases[0].Partition != 0 || d.Leases[1].Epoch != 1 {
		t.Errorf("leases %+v", d.Leases)
	}
}

// publish writes one snapshot of an instance boot.
func publish(t *testing.T, st objstore.Store, role, id, boot string, d Details, started time.Time) {
	t.Helper()
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	p, err := registry.NewPublisher(st, registry.Status{
		Tenant: "default", Instance: id, Role: role, Boot: boot, Started: started, State: registry.StateReady,
		Live: true, Ready: true, Details: b,
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond) // the first write
	if err := p.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestView(t *testing.T) {
	st := store(t)
	ar, err := archive.Open(t.Context(), st, "default", 2)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	publish(t, st, "ingestor", "ing-a", "b1", Details{Ingestor: &IngestorDetails{Writer: Writer{Events: 3}}},
		now.Add(-time.Hour))
	publish(t, st, "ingestor", "ing-a", "b2", Details{Ingestor: &IngestorDetails{}}, now)
	publish(t, st, "analyzer", "ana-x", "b1", Details{Analyzer: &AnalyzerDetails{Events: 9}}, now)
	// A backlog: two events in partition 0 or 1, and a lease on partition 0.
	w, _ := ar.NewWriter(archive.Instance{ID: "ing-a", Boot: "b2"}, archive.WriterConfig{MaxSegmentAge: time.Millisecond})
	for range 2 {
		ev := &ingest.Event{Signal: model.Traces, Received: time.Now(), Canonical: []byte("x"), Items: 1}
		if err := w.Append(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
	}
	w.Close(t.Context())
	if _, err := ar.Acquire(t.Context(), 0, archive.Instance{ID: "ana-x", Boot: "b1"}, time.Hour, now); err != nil {
		t.Fatal(err)
	}
	reg, _ := registry.NewRegistry(st, "default")
	v := NewView(reg, ar, nil, time.Minute)
	snap, err := v.Get(t.Context(), now)
	if err != nil || len(snap.Instances) != 3 || len(snap.Errors) != 0 {
		t.Fatalf("snapshot %+v %v", snap, err)
	}
	cur, total := snap.Select(Filter{Role: "ingestor", Current: true}, 0, 10)
	if total != 1 || cur[0].Boot != "b2" || cur[0].Details.Ingestor == nil {
		t.Errorf("current ingestors %+v", cur)
	}
	page, total := snap.Select(Filter{}, 1, 1)
	if total != 3 || len(page) != 1 {
		t.Errorf("page %d of %d", len(page), total)
	}
	if an, _ := snap.Select(Filter{Instance: "ana-x"}, 0, 0); an[0].Details.Analyzer.Events != 9 {
		t.Errorf("analyzer %+v", an[0])
	}
	pending := 0
	for _, p := range snap.Partitions {
		pending += p.PendingEvents
	}
	if !snap.Partitions[0].Leased || snap.Partitions[0].Holder != "ana-x" || snap.Partitions[1].Leased || pending != 2 {
		t.Errorf("partitions %+v", snap.Partitions)
	}
	// Cached within the TTL.
	publish(t, st, "main", "main-1", "b1", Details{}, now)
	if again, _ := v.Get(t.Context(), now.Add(time.Second)); len(again.Instances) != 3 {
		t.Error("the view read again within the TTL")
	}
	if fresh, _ := v.Get(t.Context(), now.Add(2*time.Minute)); len(fresh.Instances) != 4 {
		t.Errorf("after the TTL: %d instances", len(fresh.Instances))
	}
}

func TestViewPrunes(t *testing.T) {
	st := store(t)
	ar, _ := archive.Open(t.Context(), st, "default", 1)
	publish(t, st, "ingestor", "ing-old", "b1", Details{}, time.Now())
	reg, _ := registry.NewRegistry(st, "default")
	v := NewView(reg, ar, nil, time.Second)
	v.ForgetAfter = time.Minute
	later := time.Now().Add(2 * time.Hour)
	if _, err := v.Get(t.Context(), later); err != nil {
		t.Fatal(err)
	}
	if snap, _ := v.Get(t.Context(), later.Add(time.Minute)); len(snap.Instances) != 0 {
		t.Errorf("the offline snapshot is not pruned: %+v", snap.Instances)
	}
}

func TestViewKeepsOldOnError(t *testing.T) {
	st := &objstoretest.Faulty{Store: store(t)}
	ar, _ := archive.Open(t.Context(), st, "default", 1)
	reg, _ := registry.NewRegistry(st, "default")
	v := NewView(reg, ar, nil, time.Second)
	if _, err := v.Get(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	st.SetFail(func(string, string) error { return errors.New("down") })
	snap, err := v.Get(t.Context(), time.Now().Add(time.Minute))
	if err != nil || len(snap.Errors) != 1 {
		t.Errorf("snapshot %+v %v: want the old one with the error", snap, err)
	}
	v2 := NewView(reg, ar, nil, time.Second)
	if _, err := v2.Get(t.Context(), time.Now()); err == nil {
		t.Error("no error without an old snapshot")
	}
}

func TestDecodeBadDetails(t *testing.T) {
	in := decode(registry.Entry{Status: registry.Status{Details: json.RawMessage(`[1]`)}})
	if in.Partial == "" || in.Details != nil {
		t.Errorf("instance %+v", in)
	}
}

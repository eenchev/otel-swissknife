package cluster

import (
	"sync"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

func liveOf(instance string, now time.Time, reqs ...flow.RequestView) *Live {
	return &Live{Instance: instance, Boot: "b1", Updated: now, Signals: map[model.Signal]LiveSignal{
		model.Traces: {
			Detail:     stats.Detail{Summary: stats.Summary{Signal: model.Traces, Requests: uint64(len(reqs))}},
			Attributes: stats.Attributes{Resource: []stats.AttrKey{{Key: "service.name", Count: 1}}},
			Requests:   reqs,
		},
	}}
}

func TestLiveMergesIngestors(t *testing.T) {
	st := store(t)
	ls, err := NewLiveStore(st, "default")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ok := flow.RequestView{ID: 1, Received: now.Add(-2 * time.Second), Status: "ok"}
	bad := flow.RequestView{ID: 1, Received: now.Add(-time.Second), Status: "failed"}
	for _, l := range []*Live{liveOf("ing-a", now, ok), liveOf("ing-b", now, bad), liveOf("ing-old", now.Add(-time.Hour), ok)} {
		if err := ls.Publish(t.Context(), l); err != nil {
			t.Fatal(err)
		}
	}
	v := NewLiveView(ls, time.Second, time.Minute)
	d, err := v.Detail(t.Context(), model.Traces, 10)
	if err != nil || d.Requests != 2 {
		t.Fatalf("detail: %+v %v", d.Summary, err)
	}
	a, _ := v.Attributes(t.Context(), model.Traces)
	if len(a.Resource) != 1 || a.Resource[0].Count != 2 {
		t.Fatalf("attributes: %+v", a)
	}
	reqs, _ := v.Requests(t.Context(), model.Traces, "", 0)
	if len(reqs) != 2 || reqs[0].Status != "failed" || reqs[0].Source.Ingestor != "ing-b" {
		t.Fatalf("requests, newest first: %+v", reqs)
	}
	if reqs[0].ID == reqs[1].ID || reqs[0].ID >= 1<<53 {
		t.Fatalf("ids must be unique over the ingestors: %d %d", reqs[0].ID, reqs[1].ID)
	}
	if reqs, _ = v.Requests(t.Context(), model.Traces, "ok", 0); len(reqs) != 1 || reqs[0].Source.Ingestor != "ing-a" {
		t.Fatalf("status filter: %+v", reqs)
	}
	if reqs, _ = v.Requests(t.Context(), model.Traces, "", 1); len(reqs) != 1 {
		t.Fatalf("limit: %+v", reqs)
	}
	d, _ = v.Detail(t.Context(), model.Logs, 10)
	if d.Signal != model.Logs || d.ItemNoun != "log records" {
		t.Fatalf("a signal without traffic: %+v", d.Summary)
	}
}

func TestLiveViewCachesAndForgets(t *testing.T) {
	st := store(t)
	ls, _ := NewLiveStore(st, "default")
	now := time.Now()
	if err := ls.Publish(t.Context(), liveOf("ing-a", now)); err != nil {
		t.Fatal(err)
	}
	v := NewLiveView(ls, time.Hour, time.Minute)
	if got, _ := v.Get(t.Context(), now); len(got) != 1 {
		t.Fatalf("first read: %+v", got)
	}
	if err := ls.Remove(t.Context(), "ing-a"); err != nil {
		t.Fatal(err)
	}
	if got, _ := v.Get(t.Context(), now.Add(time.Second)); len(got) != 1 {
		t.Fatalf("the cache holds for the TTL: %+v", got)
	}
	if got, _ := v.Get(t.Context(), now.Add(2*time.Hour)); len(got) != 0 {
		t.Fatalf("a removed record is gone after the TTL: %+v", got)
	}
}

func TestLiveRefusesForeignKeys(t *testing.T) {
	st := store(t)
	ls, _ := NewLiveStore(st, "default")
	if err := ls.Publish(t.Context(), &Live{Instance: "../x"}); err == nil {
		t.Fatal("a bad instance id must be refused")
	}
	// A record in the key of another ingestor is not read.
	if err := ls.Publish(t.Context(), liveOf("ing-a", time.Now())); err != nil {
		t.Fatal(err)
	}
	data, _, err := st.Get(t.Context(), "live/v1/default/ing-a.json", maxLive)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Put(t.Context(), "live/v1/default/ing-b.json", data); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Put(t.Context(), "live/v1/default/ing-c.json", []byte("{")); err != nil {
		t.Fatal(err)
	}
	lives, bad, err := ls.Load(t.Context(), time.Now(), time.Minute)
	if err != nil || len(lives) != 1 || len(bad) != 2 {
		t.Fatalf("lives %d, bad %v, err %v", len(lives), bad, err)
	}
	if _, err := NewLiveStore(st, "a/b"); err == nil {
		t.Fatal("a bad tenant must be refused")
	}
}

func TestLivePrune(t *testing.T) {
	st := store(t)
	ls, _ := NewLiveStore(st, "default")
	if err := ls.Publish(t.Context(), liveOf("ing-a", time.Now())); err != nil {
		t.Fatal(err)
	}
	if n, err := ls.Prune(t.Context(), time.Now().Add(-time.Hour)); err != nil || n != 0 {
		t.Fatalf("a new record stays: %d %v", n, err)
	}
	v := NewLiveView(ls, time.Millisecond, time.Minute)
	v.ForgetAfter = time.Nanosecond
	time.Sleep(time.Millisecond)
	if _, err := v.Get(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if objs, _ := st.List(t.Context(), "live/v1/default/", "", 10); len(objs) != 0 {
		t.Fatalf("the old record must be gone: %v", objs)
	}
}

// The API reads the view from many requests at the same time: the merges
// must not change the cached records.
func TestLiveViewConcurrentReads(t *testing.T) {
	st := store(t)
	ls, _ := NewLiveStore(st, "default")
	now := time.Now()
	for _, id := range []string{"ing-a", "ing-b"} {
		l := liveOf(id, now, flow.RequestView{ID: 1, Received: now, Status: "ok"})
		l.Findings = &Findings{}
		l.Map = &LiveMap{}
		if err := ls.Publish(t.Context(), l); err != nil {
			t.Fatal(err)
		}
	}
	v := NewLiveView(ls, time.Hour, time.Minute)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			_, _ = v.Detail(t.Context(), model.Traces, 5)
			_, _ = v.Requests(t.Context(), model.Traces, "", 0)
			_ = v.Checks(t.Context(), "")
			_, _ = v.Map(t.Context(), "")
		})
	}
	wg.Wait()
	reqs, _ := v.Requests(t.Context(), model.Traces, "", 0)
	if len(reqs) != 2 || reqs[0].ID == 1 {
		t.Fatalf("requests: %+v", reqs)
	}
	if got, _ := v.Get(t.Context(), now); got[0].Signals[model.Traces].Requests[0].ID != 1 {
		t.Fatal("a merge changed the cached record")
	}
}

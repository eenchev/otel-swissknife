package e2e

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/replay"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

func startReplay(t *testing.T, base string, spec replay.Spec) (int, replay.Status) {
	t.Helper()
	code, out := postJSON(t, base+"/replays", spec)
	var st replay.Status
	_ = json.Unmarshal(out, &st)
	return code, st
}

func waitReplay(t *testing.T, base, id, state string) replay.Status {
	t.Helper()
	var st replay.Status
	eventually(t, "replay "+state, func() bool {
		getJSON(t, base+"/replays/"+id, &st)
		return st.State == state
	})
	return st
}

// A capture is replayed to a destination twice, with new timestamps and
// ids; through the pipeline; and in a loop until stopped.
func TestReplay(t *testing.T) {
	backend := start(t, "async")
	proxy := start(t, "async", grpcDest("b", backend.grpcAddr))
	base := proxy.api.URL + "/api/v1"
	for range 3 {
		if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "the backend to get 6 spans", func() bool { return backend.p.Stats.Get(model.Traces).Summary().Items == 6 })
	eventually(t, "the tail to hold 6 spans", func() bool {
		return tailOf(t, proxy.p.Captures, model.Traces).Info().Buffered == 6
	})

	code, st := startReplay(t, base, replay.Spec{
		Capture: "tail-traces", Destination: "b", Speed: 0, Loops: 2, TimeShift: true, NewIDs: true,
	})
	if code != http.StatusOK || st.Total != 3 {
		t.Fatalf("start: %d %+v", code, st)
	}
	st = waitReplay(t, base, st.ID, replay.StateDone)
	if st.Requests != 6 || st.Items != 12 || st.Errors != 0 || st.Pass != 2 {
		t.Errorf("status %+v", st)
	}
	eventually(t, "the replayed spans at the backend", func() bool {
		return backend.p.Stats.Get(model.Traces).Summary().Items == 18
	})
	// The replay is not captured again at the proxy.
	if n := tailOf(t, proxy.p.Captures, model.Traces).Info().Buffered; n != 6 {
		t.Errorf("the proxy captured the replay: %d items", n)
	}

	// Through the pipeline, at most 50 requests a second.
	t0 := time.Now()
	_, st = startReplay(t, base, replay.Spec{Capture: "tail-traces", Loops: 1, Rate: 50})
	st = waitReplay(t, base, st.ID, replay.StateDone)
	if st.Requests != 3 || time.Since(t0) < 40*time.Millisecond {
		t.Errorf("rate: %+v in %s", st, time.Since(t0))
	}
	eventually(t, "the pipeline replay at the backend", func() bool {
		return backend.p.Stats.Get(model.Traces).Summary().Items == 24
	})

	// A loop runs until it is stopped.
	_, st = startReplay(t, base, replay.Spec{Capture: "tail-traces", Destination: "b", Speed: 1, Rate: 20})
	time.Sleep(100 * time.Millisecond)
	if code, _ := postJSON(t, base+"/replays/"+st.ID+"/stop", nil); code != http.StatusOK {
		t.Fatalf("stop: %d", code)
	}
	waitReplay(t, base, st.ID, replay.StateStopped)
	var list struct{ Replays []replay.Status }
	getJSON(t, base+"/replays", &list)
	if len(list.Replays) != 3 || list.Replays[0].ID != st.ID {
		t.Errorf("list %+v", list)
	}

	for _, bad := range []replay.Spec{
		{Capture: "nope"},
		{Capture: "tail-traces", Destination: "nope"},
		{Capture: "tail-traces", Speed: -1},
		{Capture: "tail-logs"},
		{Capture: "tail-traces", Source: "store"},
	} {
		if code, _ := startReplay(t, base, bad); code == http.StatusOK {
			t.Errorf("%+v accepted", bad)
		}
	}
	if code, _ := postJSON(t, base+"/replays/99/stop", nil); code != http.StatusNotFound {
		t.Errorf("stop unknown: %d", code)
	}
}

// A capture is replayed from the store, so also after a restart: from
// SQLite, and from encrypted segments in files.
func TestReplayFromStore(t *testing.T) {
	stores := map[string]storage.Config{
		"sqlite": {Type: storage.TypeSQLite},
		"encrypted-segments": {
			Type: storage.TypeFile, Encryption: storage.Encryption{Key: "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="},
		},
	}
	for name, cfg := range stores {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := cfg.Validate(dir); err != nil {
				t.Fatal(err)
			}
			id, err := storage.NewIdentity("", dir)
			if err != nil {
				t.Fatal(err)
			}
			st, err := storage.Open(cfg, dir, id)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			replayFromStore(t, st)
		})
	}
}

func replayFromStore(t *testing.T, st storage.Store) {
	t.Helper()
	backend := start(t, "async")
	proxy := start(t, "async", grpcDest("b", backend.grpcAddr))
	proxy.p.Captures.SetStore(st)
	base := proxy.api.URL + "/api/v1"
	if code, out := postJSON(t, base+"/captures", map[string]any{"id": "rec", "signal": "traces", "persist": true}); code != http.StatusOK {
		t.Fatalf("capture: %d %s", code, out)
	}
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the capture", func() bool {
		s, _ := proxy.p.Captures.Session("rec")
		return s.Info().Buffered == 2
	})
	if err := proxy.p.Captures.Save(); err != nil {
		t.Fatal(err)
	}
	// Delete removes the capture from the store too.
	_ = proxy.p.Captures.Delete("rec")
	if code, _ := startReplay(t, base, replay.Spec{Capture: "rec", Source: "store", Destination: "b", Loops: 1}); code != http.StatusNotFound {
		t.Errorf("deleted capture: %d", code)
	}
	// A stored capture is replayed from the store.
	if code, out := postJSON(t, base+"/captures", map[string]any{"id": "rec2", "signal": "traces", "persist": true}); code != http.StatusOK {
		t.Fatalf("capture: %d %s", code, out)
	}
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the second capture", func() bool {
		s, _ := proxy.p.Captures.Session("rec2")
		return s.Info().Buffered == 2
	})
	if err := proxy.p.Captures.Save(); err != nil {
		t.Fatal(err)
	}
	var stats storage.Stats
	getJSON(t, base+"/storage", &stats)
	var meta struct{ Persist bool }
	getJSON(t, base+"/meta/traces", &meta)
	if !meta.Persist {
		t.Error("meta says persist does not work with a store")
	}
	if len(stats.Captures) != 1 || stats.Captures[0].ID != "rec2" || stats.Captures[0].Items != 2 || stats.Captures[0].Bytes <= 0 {
		t.Errorf("storage %+v", stats)
	}
	// The proxy forwards in the background: wait for both exports at the
	// backend, else a late copy counts as a replayed span.
	eventually(t, "the forwarded spans at the backend", func() bool {
		return backend.p.Stats.Get(model.Traces).Summary().Items == 4
	})
	before := backend.p.Stats.Get(model.Traces).Summary().Items
	code, rs := startReplay(t, base, replay.Spec{Capture: "rec2", Source: "store", Destination: "b", Loops: 1})
	if code != http.StatusOK {
		t.Fatalf("start: %d %+v", code, rs)
	}
	waitReplay(t, base, rs.ID, replay.StateDone)
	eventually(t, "the stored spans at the backend", func() bool {
		return backend.p.Stats.Get(model.Traces).Summary().Items == before+2
	})
}

// Without a store, the captures stay in memory.
func TestStorageMemory(t *testing.T) {
	proxy := start(t, "async")
	var stats storage.Stats
	getJSON(t, proxy.api.URL+"/api/v1/storage", &stats)
	if stats.Type != "memory" || stats.Captures == nil || len(stats.Captures) != 0 {
		t.Errorf("storage %+v", stats)
	}
	var meta struct{ Persist bool }
	getJSON(t, proxy.api.URL+"/api/v1/meta/traces", &meta)
	if meta.Persist {
		t.Error("meta says persist works without a store")
	}
}

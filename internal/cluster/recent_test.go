package cluster

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

func tailWith(data string) []storage.Capture {
	return []storage.Capture{{
		ID: "tail-logs", Meta: json.RawMessage(`{"spec":{}}`), Items: []storage.Item{{Data: json.RawMessage(data)}},
	}}
}

func anIdentity(name string) storage.Identity {
	return storage.Identity{Tenant: "default", Part: storage.Part{Ingestor: name, Boot: "b1"}}
}

func recentStore(t *testing.T, st objstore.Store) *RecentStore {
	t.Helper()
	s, err := NewRecentStore(st, "default")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Main gets the tails of all analyzers when one of them changed, and
// nothing when none did.
func TestRecentStore(t *testing.T) {
	st := store(t)
	a, b, main := recentStore(t, st), recentStore(t, st), recentStore(t, st)
	const item = `{"seq":7,"captured":"2026-12-22T10:00:00Z"}`
	load := func(now time.Time, want int) []storage.Capture {
		t.Helper()
		got, err := main.Load(t.Context(), now)
		if err != nil || len(got) != want {
			t.Fatalf("Load = %d tails, %v; want %d", len(got), err, want)
		}
		return got
	}
	now := time.Now()
	load(now, 0)
	if err := a.Publish(t.Context(), anIdentity("an-a"), tailWith(item)); err != nil {
		t.Fatal(err)
	}
	got := load(now, 1)[0]
	if got.ID != "tail-logs" || got.Origin != anIdentity("an-a") || got.Items[0].Seq != 7 || string(got.Items[0].Data) != item {
		t.Errorf("loaded %+v", got)
	}
	load(now, 0) // nothing changed
	if err := a.Publish(t.Context(), anIdentity("an-a"), tailWith(item)); err != nil {
		t.Fatal(err)
	}
	load(now, 0) // the same record is not written again
	if err := b.Publish(t.Context(), anIdentity("an-b"), tailWith(item)); err != nil {
		t.Fatal(err)
	}
	load(now, 2)
	if err := b.Publish(t.Context(), anIdentity("an-b"), nil); err != nil {
		t.Fatal(err)
	}
	if err := b.Remove(t.Context(), "an-b"); err != nil {
		t.Fatal(err)
	}
	load(now, 0)
	load(now.Add(2*keepRecent), 0) // removes the old record
	if objs, err := st.List(t.Context(), main.prefix(), "", 10); err != nil || len(objs) != 0 {
		t.Errorf("records left: %v %v", objs, err)
	}
}

// A broken record gives an error and hides no other record.
func TestRecentStoreBroken(t *testing.T) {
	st := store(t)
	s := recentStore(t, st)
	if err := s.Publish(t.Context(), anIdentity("an-a"), tailWith(`{"seq":1}`)); err != nil {
		t.Fatal(err)
	}
	for key, data := range map[string]string{
		"not-zstd": "x", "not-json": string(s.enc.EncodeAll([]byte("x"), nil)),
		"other-id": string(s.enc.EncodeAll([]byte(`{"version":1}`), nil)),
	} {
		if _, err := st.Put(t.Context(), s.key(key), []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Load(t.Context(), time.Now())
	if err == nil || len(got) != 1 {
		t.Errorf("Load = %d tails, %v; want 1 and an error", len(got), err)
	}
	if _, err := NewRecentStore(st, "../x"); err == nil {
		t.Error("a bad tenant works")
	}
	if err := s.Publish(t.Context(), anIdentity("../x"), tailWith(`{"seq":1}`)); err == nil {
		t.Error("a bad instance works")
	}
}

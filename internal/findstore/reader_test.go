package findstore

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// writeEvents writes n events of one ingestor boot and returns the
// streams that got them, with their last seq.
func writeEvents(t *testing.T, ar *archive.Archive, n int) map[int]map[archive.Stream]uint64 {
	t.Helper()
	w, err := ar.NewWriter(archive.Instance{ID: "ing-1", Boot: "boot-1"},
		archive.WriterConfig{MaxSegmentEvents: 1, MaxSegmentAge: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	for i := range n {
		ev := &ingest.Event{
			Signal: model.Traces, Protocol: ingest.ProtocolOTLP, Received: time.Now(),
			Canonical: []byte{byte(i)}, Items: 1,
		}
		if err := w.Append(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
	}
	w.Close(t.Context())
	out := map[int]map[archive.Stream]uint64{}
	for p := range ar.Partitions() {
		streams, err := ar.Streams(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range streams {
			ms, err := ar.Committed(t.Context(), p, s, 0, 1000)
			if err != nil {
				t.Fatal(err)
			}
			if out[p] == nil {
				out[p] = map[archive.Stream]uint64{}
			}
			out[p][s] = ms[len(ms)-1].Last
		}
	}
	return out
}

func TestReaderStates(t *testing.T) {
	e := newEnv(t)
	ar, err := archive.Open(t.Context(), e.st, "default", 4)
	if err != nil {
		t.Fatal(err)
	}
	last := writeEvents(t, ar, 40)
	a, pa := e.store(t)
	// p0: committed up to the end (ok); p1: committed, then 0 marks with
	// waiting segments and an old commit (stale); p2: its snapshot is gone
	// (missing); p3: no commit (empty, also with waiting segments).
	for p := range 3 {
		if _, err := a.Claim(t.Context(), lease(p, 1, "an-a")); err != nil {
			t.Fatal(err)
		}
	}
	feed(t, pa, a, 0)
	if err := a.Commit(t.Context(), lease(0, 1, "an-a"), last[0]); err != nil {
		t.Fatal(err)
	}
	if err := a.Commit(t.Context(), lease(1, 1, "an-a"), map[archive.Stream]uint64{}); err != nil {
		t.Fatal(err)
	}
	if err := a.Commit(t.Context(), lease(2, 1, "an-a"), last[2]); err != nil {
		t.Fatal(err)
	}
	c2, _, _, _ := ReadCommit(t.Context(), e.st, a.commitKey(2))
	if err := e.st.Delete(t.Context(), c2.Snapshot); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(e.st, ar, "default")
	if err != nil {
		t.Fatal(err)
	}
	r.StaleAfter = time.Minute
	parts, sets := r.Read(t.Context(), time.Now().Add(2*time.Minute))
	want := []string{StateOK, StateStale, StateMissing, StateEmpty}
	for p, w := range want {
		if parts[p].State != w {
			t.Errorf("partition %d: state %s (%s), want %s", p, parts[p].State, parts[p].Error, w)
		}
	}
	if len(sets) != 2 || piiCount(sets[0]) != 1 {
		t.Fatalf("%d sets: ok and stale have findings, missing has none", len(sets))
	}
	ok := parts[0]
	if ok.Usage == nil || ok.Usage.PII.Rows != 1 || ok.Usage.PII.Cap != 125 || ok.Committed.IsZero() {
		t.Errorf("usage %+v, committed %v", ok.Usage, ok.Committed)
	}
	for _, pos := range ok.Positions {
		if pos.Waiting || pos.Mark != last[0][pos.Stream] || pos.Checkpoint != 0 {
			t.Errorf("position %+v: the mark is ahead of the checkpoint, nothing waits", pos)
		}
	}
	if len(parts[1].Positions) == 0 || !parts[1].Positions[0].Waiting {
		t.Errorf("stale positions %+v", parts[1].Positions)
	}

	// Without a newer commit, a fresh read is current (not stale).
	r.read = time.Time{}
	parts, _ = r.Read(t.Context(), time.Now())
	if parts[1].State != StateOK || parts[3].State != StateEmpty {
		t.Errorf("states now %s %s, want ok and empty", parts[1].State, parts[3].State)
	}

	// A bad snapshot is bad, not zero.
	b, _ := e.store(t)
	if _, err := b.Claim(t.Context(), lease(3, 1, "an-b")); err != nil {
		t.Fatal(err)
	}
	if err := b.Commit(t.Context(), lease(3, 1, "an-b"), last[3]); err != nil {
		t.Fatal(err)
	}
	c3, _, _, _ := ReadCommit(t.Context(), e.st, b.commitKey(3))
	if _, err := e.st.Put(t.Context(), c3.Snapshot, []byte("junk")); err != nil {
		t.Fatal(err)
	}
	r.read = time.Time{}
	if parts, _ = r.Read(t.Context(), time.Now()); parts[3].State != StateBad {
		t.Errorf("state %s, want bad", parts[3].State)
	}
	// The TTL keeps a read.
	before := parts
	if again, _ := r.Read(t.Context(), time.Now()); &again[0] != &before[0] {
		t.Error("a read within the TTL must not read again")
	}
}

// The analyzer commits and removes the old snapshot while Main is between
// the commit record and the snapshot: Main reads the new one.
func TestReaderDuringCommit(t *testing.T) {
	e := newEnv(t)
	ar, err := archive.Open(t.Context(), e.st, "default", 1)
	if err != nil {
		t.Fatal(err)
	}
	a, pa := e.store(t)
	l := lease(0, 1, "an-a")
	if _, err := a.Claim(t.Context(), l); err != nil {
		t.Fatal(err)
	}
	feed(t, pa, a, 0)
	if err := a.Commit(t.Context(), l, nil); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	e.st.SetFail(func(op, key string) error {
		if op == "get" && strings.Contains(key, "/snap/") {
			once.Do(func() {
				if err := a.Commit(t.Context(), l, nil); err != nil {
					t.Error(err)
				}
			})
		}
		return nil
	})
	r, err := NewReader(e.st, ar, "default")
	if err != nil {
		t.Fatal(err)
	}
	parts, sets := r.Read(t.Context(), time.Now())
	if parts[0].State != StateOK || len(sets) != 1 {
		t.Errorf("state %s (%s), want ok", parts[0].State, parts[0].Error)
	}
}

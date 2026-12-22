package findstore

import (
	"encoding/json"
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
		if _, _, err := a.Claim(t.Context(), lease(p, 1, "an-a")); err != nil {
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
	r.last.Forget()
	parts, _ = r.Read(t.Context(), time.Now())
	if parts[1].State != StateOK || parts[3].State != StateEmpty {
		t.Errorf("states now %s %s, want ok and empty", parts[1].State, parts[3].State)
	}

	// A bad snapshot is bad, not zero.
	b, _ := e.store(t)
	if _, _, err := b.Claim(t.Context(), lease(3, 1, "an-b")); err != nil {
		t.Fatal(err)
	}
	if err := b.Commit(t.Context(), lease(3, 1, "an-b"), last[3]); err != nil {
		t.Fatal(err)
	}
	c3, _, _, _ := ReadCommit(t.Context(), e.st, b.commitKey(3))
	if _, err := e.st.Put(t.Context(), c3.Snapshot, []byte("junk")); err != nil {
		t.Fatal(err)
	}
	r.last.Forget()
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
	if _, _, err := a.Claim(t.Context(), l); err != nil {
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

// staleReader is a reader over one partition with two ingestor boots, an
// analyzer that claimed the partition, and the last seq of each stream.
func staleReader(t *testing.T) (*env, *Reader, *Store, map[archive.Stream]uint64) {
	t.Helper()
	e := newEnv(t)
	ar, err := archive.Open(t.Context(), e.st, "default", 1)
	if err != nil {
		t.Fatal(err)
	}
	last := writeEvents(t, ar, 3)[0]
	r, err := NewReader(e.st, ar, "default")
	if err != nil {
		t.Fatal(err)
	}
	r.StaleAfter = time.Minute
	a, _ := e.store(t)
	if _, _, err := a.Claim(t.Context(), lease(0, 1, "an-a")); err != nil {
		t.Fatal(err)
	}
	return e, r, a, last
}

func readState(t *testing.T, r *Reader, now time.Time) Partition {
	t.Helper()
	r.last.Forget()
	parts, _ := r.Read(t.Context(), now)
	return parts[0]
}

// rewrite changes the commit record of partition 0.
func (e *env) rewrite(t *testing.T, a *Store, change func(*Commit)) {
	t.Helper()
	c := e.commit(t)
	change(&c)
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	e.put(t, a.commitKey(0), b)
}

// A partition was idle for long, then an event arrives: its findings are
// not stale before the event waits for the stale time.
func TestIdlePartitionIsNotStale(t *testing.T) {
	e, r, a, last := staleReader(t)
	for s := range last {
		last[s]-- // one segment waits, it arrived now
	}
	if err := a.Commit(t.Context(), lease(0, 1, "an-a"), last); err != nil {
		t.Fatal(err)
	}
	e.rewrite(t, a, func(c *Commit) {
		c.Committed = c.Committed.Add(-time.Hour)
		c.Marks[0].Moved = c.Committed
	})
	if p := readState(t, r, time.Now()); p.State != StateOK || !p.Positions[0].Waiting || p.Positions[0].Since.IsZero() {
		t.Errorf("a new event in an idle partition: %s, %+v", p.State, p.Positions)
	}
	if p := readState(t, r, time.Now().Add(2*time.Minute)); p.State != StateStale {
		t.Errorf("the event waits for 2 minutes: %s, want stale", p.State)
	}
}

// One stream stands still while the commits of the others go on: the
// partition is stale.
func TestStuckStreamIsStale(t *testing.T) {
	e, r, a, last := staleReader(t)
	other := archive.Stream{Ingestor: "ing-2", Boot: "b"}
	l := lease(0, 1, "an-a")
	for s := range last {
		last[s] = 1
	}
	for i := range 2 {
		last[other] = uint64(i + 1)
		if err := a.Commit(t.Context(), l, last); err != nil {
			t.Fatal(err)
		}
	}
	later := time.Now().Add(2 * time.Minute)
	// The last commit was just before later, but only the other stream
	// moved.
	e.rewrite(t, a, func(c *Commit) {
		c.Committed = later
		for i := range c.Marks {
			if c.Marks[i].Stream == other {
				c.Marks[i].Moved = later
			}
		}
	})
	if p := readState(t, r, later); p.State != StateStale {
		t.Errorf("one stream stands still: %s, want stale", p.State)
	}
	// A record of an older version has no Moved: its commit time counts.
	e.rewrite(t, a, func(c *Commit) {
		for i := range c.Marks {
			c.Marks[i].Moved = time.Time{}
		}
	})
	if p := readState(t, r, later); p.State != StateOK {
		t.Errorf("a record without moves: %s, want ok", p.State)
	}
}

// Main tells a damaged commit record as bad, not as missing, and tells a
// loss also after the next commit.
func TestReaderTellsLossAndBadRecord(t *testing.T) {
	e, r, a, last := staleReader(t)
	l := lease(0, 1, "an-a")
	if err := a.Commit(t.Context(), l, last); err != nil {
		t.Fatal(err)
	}
	if p := readState(t, r, time.Now()); p.State != StateOK || p.Lost != nil {
		t.Fatalf("%s, lost %+v", p.State, p.Lost)
	}
	e.put(t, e.commit(t).Snapshot, []byte("x"))
	b, _ := e.store(t)
	l = lease(0, 2, "an-b")
	if _, lost, err := b.Claim(t.Context(), l); err != nil || !lost {
		t.Fatalf("lost %v, %v", lost, err)
	}
	if err := b.Commit(t.Context(), l, last); err != nil {
		t.Fatal(err)
	}
	if p := readState(t, r, time.Now()); p.State != StateOK || p.Lost == nil || p.Lost.Count != 1 {
		t.Errorf("after the next commit: %s, lost %+v", p.State, p.Lost)
	}
	e.put(t, a.commitKey(0), []byte("{"))
	if p := readState(t, r, time.Now()); p.State != StateBad || p.Error == "" {
		t.Errorf("a damaged commit record: %s", p.State)
	}
}

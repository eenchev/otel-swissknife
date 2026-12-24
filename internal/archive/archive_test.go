package archive

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
)

// The archive conformance suite runs on each backend.
func forEach(t *testing.T, test func(t *testing.T, st *objstoretest.Faulty)) {
	t.Helper()
	for name, open := range objstoretest.Backends(t) {
		t.Run(name, func(t *testing.T) { test(t, &objstoretest.Faulty{Store: open()}) })
	}
}

var (
	ctx     = context.Background()
	ingA    = Instance{ID: "ing-a", Boot: "boot-1"}
	anaX    = Instance{ID: "ana-x", Boot: "boot-1"}
	anaY    = Instance{ID: "ana-y", Boot: "boot-1"}
	fastCfg = WriterConfig{MaxSegmentEvents: 10, MaxSegmentAge: 5 * time.Millisecond, RetryMax: 20 * time.Millisecond}
)

func open(t *testing.T, st objstore.Store, partitions int) *Archive {
	t.Helper()
	a, err := Open(ctx, st, "default", partitions)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func event(i int) *ingest.Event {
	return &ingest.Event{
		Signal: model.Traces, Protocol: ingest.ProtocolOTLP, Received: time.Now(),
		Canonical: []byte(fmt.Sprintf("payload-%d", i)), Items: 1,
	}
}

// appendAll appends n events in parallel and fails the test on an error.
func appendAll(t *testing.T, w *Writer, n int) []string {
	t.Helper()
	ids := make([]string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			ev := event(i)
			if err := w.Append(ctx, ev); err != nil {
				t.Error(err)
			}
			ids[i] = ev.ID
		})
	}
	wg.Wait()
	return ids
}

// readAll reads all committed events after the checkpoints, by id.
func readAll(t *testing.T, a *Archive) map[string]*ingest.Event {
	t.Helper()
	out := map[string]*ingest.Event{}
	for p := range a.Partitions() {
		streams, err := a.Streams(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range streams {
			ms, err := a.History(ctx, p, s, 0, 100000)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range ms {
				evs, err := a.Read(ctx, m)
				if err != nil {
					t.Fatal(err)
				}
				for _, ev := range evs {
					if _, dup := out[ev.ID]; dup {
						t.Errorf("event %s twice", ev.ID)
					}
					out[ev.ID] = ev
				}
			}
		}
	}
	return out
}

func TestLayout(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 4)
		if a.Partitions() != 4 || a.Tenant() != "default" {
			t.Fatalf("layout %+v", a.layout)
		}
		if b := open(t, st, 0); b.Partitions() != 4 {
			t.Fatalf("stored partitions not taken: %d", b.Partitions())
		}
		if _, err := Open(ctx, st, "default", 8); !errors.Is(err, ErrLayout) {
			t.Fatalf("other partition count: %v", err)
		}
		if _, err := Open(ctx, st, "../x", 4); err == nil {
			t.Fatal("bad tenant accepted")
		}
		if _, err := Open(ctx, st, "default", 2000); err == nil {
			t.Fatal("too many partitions accepted")
		}
		if _, err := a.NewWriter(Instance{ID: "a/b", Boot: "x"}, fastCfg); err == nil {
			t.Fatal("bad ingestor id accepted")
		}
	})
}

func TestWriteAndRead(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 4)
		w, err := a.NewWriter(ingA, fastCfg)
		if err != nil {
			t.Fatal(err)
		}
		ids := appendAll(t, w, 95)
		w.Close(ctx)
		got := readAll(t, a)
		if len(got) != len(ids) {
			t.Fatalf("read %d events, wrote %d", len(got), len(ids))
		}
		for _, id := range ids {
			ev := got[id]
			if ev == nil || ev.Ingestor != "ing-a" || ev.Boot != "boot-1" || ev.Tenant != "default" {
				t.Fatalf("event %s: %+v", id, ev)
			}
		}
		if w.Stats.Events.Load() != 95 || w.Stats.Pending.Load() != 0 || w.Stats.Segments.Load() < 10 {
			t.Errorf("stats: events %d, pending %d, segments %d", w.Stats.Events.Load(), w.Stats.Pending.Load(),
				w.Stats.Segments.Load())
		}
		if err := w.Append(ctx, event(0)); !errors.Is(err, ErrClosed) {
			t.Errorf("append after close: %v", err)
		}
	})
}

// The segments of a stream are gap free and in order, and each manifest
// matches its data.
func TestSegmentsInOrder(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 1)
		w, _ := a.NewWriter(ingA, fastCfg)
		appendAll(t, w, 55)
		w.Close(ctx)
		ms, err := a.Committed(ctx, 0, Stream{"ing-a", "boot-1"}, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		events := 0
		for i, m := range ms {
			if m.First != uint64(i+1) || m.Last != m.First {
				t.Fatalf("manifest %d has seq %d-%d", i, m.First, m.Last)
			}
			events += m.Events
			if m.Signals["traces"] != m.Events || m.FirstReceived.IsZero() {
				t.Errorf("manifest %+v", m)
			}
		}
		if events != 55 {
			t.Fatalf("%d events in the manifests", events)
		}
		if after, _ := a.Committed(ctx, 0, Stream{"ing-a", "boot-1"}, ms[1].Last, 100); len(after) != len(ms)-2 {
			t.Fatalf("after seq 2: %d manifests, want %d", len(after), len(ms)-2)
		}
	})
}

// A segment without its manifest is not committed: the append fails,
// no reader sees it, and the retention removes it.
func TestIncompleteWrite(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 1)
		tctx, cancel := context.WithCancel(ctx)
		var tries atomic.Int64
		st.SetFail(func(op, key string) error {
			if op == "create" && strings.Contains(key, "/man/") {
				if tries.Add(1) == 3 {
					cancel() // the client gives up after some tries
				}
				return objstoretest.ErrInjected
			}
			return nil
		})
		w, _ := a.NewWriter(ingA, fastCfg)
		err := w.Append(tctx, event(1))
		cancel()
		if !errors.Is(err, ingest.ErrUnavailable) {
			t.Fatalf("append with failing manifests: %v", err)
		}
		if got := readAll(t, a); len(got) != 0 {
			t.Fatalf("a segment without manifest is visible: %d events", len(got))
		}
		w.Close(tctx) // gives up: the store still fails
		if w.Stats.Retries.Load() == 0 || w.Stats.Failed.Load() == 0 {
			t.Errorf("retries %d, failed %d", w.Stats.Retries.Load(), w.Stats.Failed.Load())
		}
		st.SetFail(nil)
		l, err := a.Acquire(ctx, 0, anaX, 2*time.Hour, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		res, err := a.Expire(ctx, l, time.Millisecond, time.Now().Add(time.Hour))
		if err != nil || res.Orphans != 1 {
			t.Fatalf("expire: %+v %v", res, err)
		}
	})
}

// A lost answer of a manifest write: the retry finds the manifest and the
// append succeeds once.
func TestManifestAnswerLost(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 1)
		var once sync.Once
		st.SetFail(func(op, key string) error {
			if op == "create" && strings.Contains(key, "/man/") {
				var err error
				once.Do(func() {
					_, _ = st.Store.Create(ctx, key, mustManifest(t, st, key))
					err = objstoretest.ErrInjected
				})
				return err
			}
			return nil
		})
		w, _ := a.NewWriter(ingA, fastCfg)
		if err := w.Append(ctx, event(1)); err != nil {
			t.Fatalf("append: %v", err)
		}
		w.Close(ctx)
		if got := readAll(t, a); len(got) != 1 {
			t.Fatalf("%d events", len(got))
		}
	})
}

// mustManifest builds the manifest that the writer is about to write,
// from its segment.
func mustManifest(t *testing.T, st *objstoretest.Faulty, manKey string) []byte {
	t.Helper()
	segKey := strings.Replace(strings.Replace(manKey, "/man/", "/seg/", 1), ".json", ".seg", 1)
	data, _, err := st.Store.Get(ctx, segKey, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := unpack(data, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	recs, _ := decodeSegment(raw)
	m := Manifest{
		Segment: segKey, SHA256: sha(data), Bytes: int64(len(data)), RawBytes: int64(len(raw)), Events: len(recs),
	}
	b, _ := jsonBytes(m)
	return b
}

func TestChecksums(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 1)
		w, _ := a.NewWriter(ingA, fastCfg)
		appendAll(t, w, 3)
		w.Close(ctx)
		ms, _ := a.Committed(ctx, 0, Stream{"ing-a", "boot-1"}, 0, 10)
		m := ms[0]
		data, _, _ := st.Get(ctx, m.Segment, m.Bytes)
		bad := bytes.Clone(data)
		bad[len(bad)-1] ^= 0xff
		if _, err := st.Put(ctx, m.Segment, bad); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Read(ctx, m); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("changed byte: %v", err)
		}
		if _, err := st.Put(ctx, m.Segment, append(bytes.Clone(data), 1)); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Read(ctx, m); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("longer segment: %v", err)
		}
		if _, err := st.Put(ctx, m.Segment, data[:len(data)-1]); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Read(ctx, m); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("shorter segment: %v", err)
		}
		if _, err := decodeSegment([]byte("nope")); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("no header: %v", err)
		}
		if _, err := decodeSegment([]byte(segMagic + "\x05ab")); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("short record: %v", err)
		}
	})
}

func TestPayloadReference(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 1)
		cfg := fastCfg
		cfg.MaxEventBytes = 512
		w, _ := a.NewWriter(ingA, cfg)
		ev := event(1)
		ev.Canonical = bytes.Repeat([]byte("x"), 4096)
		ev.Raw = &ingest.Raw{Data: bytes.Repeat([]byte("r"), 4096)}
		if err := w.Append(ctx, ev); err != nil {
			t.Fatal(err)
		}
		w.Close(ctx)
		got := readAll(t, a)[ev.ID]
		if got == nil || got.CanonicalRef == nil || got.RawRef == nil || len(got.Canonical) != 0 {
			t.Fatalf("event %+v", got)
		}
		if err := a.Resolve(got); err != nil || len(got.Canonical) != 4096 {
			t.Fatalf("resolve: %v, %d bytes", err, len(got.Canonical))
		}
	})
}

// Over MaxPendingBytes, Append fails at once with a retryable error.
func TestBackpressure(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 1)
		st.SetFail(func(op, _ string) error {
			if op == "create" {
				return objstoretest.ErrInjected
			}
			return nil
		})
		cfg := fastCfg
		cfg.MaxPendingBytes = 300
		w, _ := a.NewWriter(ingA, cfg)
		var wg sync.WaitGroup
		errs := make(chan error, 40)
		for i := range 40 {
			wg.Go(func() {
				tctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
				defer cancel()
				errs <- w.Append(tctx, event(i))
			})
		}
		wg.Wait()
		close(errs)
		pressure := 0
		for err := range errs {
			if !errors.Is(err, ingest.ErrUnavailable) {
				t.Fatalf("not retryable: %v", err)
			}
			if errors.Is(err, ErrBackpressure) {
				pressure++
			}
		}
		if pressure == 0 || w.Stats.Backpressure.Load() == 0 {
			t.Fatal("no backpressure")
		}
		tctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		w.Close(tctx)
		if w.Stats.Pending.Load() != 0 {
			t.Fatalf("pending %d after close", w.Stats.Pending.Load())
		}
	})
}

// Writers of many boots write the same partition at the same time: no
// segment collides, and each event is read once.
func TestConcurrentWriters(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 2)
		var wg sync.WaitGroup
		var mu sync.Mutex
		var all []string
		for i := range 4 {
			wg.Go(func() {
				w, err := a.NewWriter(Instance{ID: "ing", Boot: fmt.Sprintf("b%d", i)}, fastCfg)
				if err != nil {
					t.Error(err)
					return
				}
				ids := appendAll(t, w, 60)
				w.Close(ctx)
				mu.Lock()
				all = append(all, ids...)
				mu.Unlock()
			})
		}
		wg.Wait()
		got := readAll(t, a)
		if len(got) != len(all) || len(all) != 240 {
			t.Fatalf("read %d of %d events", len(got), len(all))
		}
		streams, _ := a.Streams(ctx, 0)
		if len(streams) != 4 {
			t.Fatalf("streams %+v", streams)
		}
	})
}

func TestLeases(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 2)
		now := time.Now()
		lx, err := a.Acquire(ctx, 0, anaX, time.Minute, now)
		if err != nil || lx.Epoch != 1 {
			t.Fatalf("acquire: %+v %v", lx, err)
		}
		if _, err := a.Acquire(ctx, 0, anaY, time.Minute, now); !errors.Is(err, ErrLeased) {
			t.Fatalf("second analyzer: %v", err)
		}
		if again, err := a.Acquire(ctx, 0, anaX, time.Minute, now); err != nil || again.Epoch != 1 {
			t.Fatalf("same analyzer again: %+v %v", again, err)
		}
		lx, _ = a.Acquire(ctx, 0, anaX, time.Minute, now) // the newest etag
		if err := a.Renew(ctx, lx, time.Minute, now.Add(30*time.Second)); err != nil {
			t.Fatalf("renew: %v", err)
		}
		later := now.Add(5 * time.Minute)
		ly, err := a.Acquire(ctx, 0, anaY, time.Minute, later)
		if err != nil || ly.Epoch != 2 {
			t.Fatalf("takeover after expiry: %+v %v", ly, err)
		}
		if err := a.Renew(ctx, lx, time.Minute, later.Add(-4*time.Minute)); !errors.Is(err, ErrLeaseLost) {
			t.Fatalf("renew by the old holder: %v", err)
		}
		if err := a.Renew(ctx, lx, time.Minute, later); !errors.Is(err, ErrLeaseLost) {
			t.Fatalf("renew after expiry: %v", err)
		}
		s := Stream{"ing-a", "boot-1"}
		if err := a.Advance(ctx, lx, s, 1, 1, time.Time{}, later.Add(-4*time.Minute)); !errors.Is(err, ErrLeaseLost) {
			t.Fatalf("advance by the old holder: %v", err)
		}
		if err := a.Advance(ctx, ly, s, 1, 1, time.Time{}, later); err != nil {
			t.Fatal(err)
		}
		ls, err := a.Leases(ctx)
		if err != nil || len(ls) != 1 || ls[0].Analyzer != anaY {
			t.Fatalf("leases %+v %v", ls, err)
		}
		if err := a.Release(ctx, ly, later); err != nil {
			t.Fatal(err)
		}
		if lx2, err := a.Acquire(ctx, 0, anaX, time.Minute, later.Add(time.Second)); err != nil || lx2.Epoch != 3 {
			t.Fatalf("acquire after release: %+v %v", lx2, err)
		}
		if _, err := a.Acquire(ctx, 9, anaX, time.Minute, now); err == nil {
			t.Fatal("bad partition accepted")
		}
		// Of many analyzers that race for a free lease, one wins.
		var wins sync.WaitGroup
		won := make(chan Instance, 8)
		for i := range 8 {
			wins.Go(func() {
				id := Instance{ID: fmt.Sprintf("ana-%d", i), Boot: "b"}
				if _, err := a.Acquire(ctx, 1, id, time.Minute, now); err == nil {
					won <- id
				} else if !errors.Is(err, ErrLeased) {
					t.Error(err)
				}
			})
		}
		wins.Wait()
		close(won)
		if n := len(won); n != 1 {
			t.Fatalf("%d analyzers got the lease", n)
		}
	})
}

// A checkpoint never moves back; a repeated step changes nothing.
func TestCheckpoints(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 1)
		now := time.Now()
		l, _ := a.Acquire(ctx, 0, anaX, time.Minute, now)
		s := Stream{"ing-a", "boot-1"}
		if cp, err := a.Checkpoint(ctx, 0, s); err != nil || cp.Seq != 0 {
			t.Fatalf("new checkpoint: %+v %v", cp, err)
		}
		for _, seq := range []uint64{3, 3, 2, 5} {
			if err := a.Advance(ctx, l, s, seq, 1, time.Time{}, now); err != nil {
				t.Fatal(err)
			}
		}
		cp, _ := a.Checkpoint(ctx, 0, s)
		if cp.Seq != 5 || cp.Events != 2 || cp.Analyzer != anaX || cp.Ingestor != "ing-a" || cp.Epoch != 1 {
			t.Fatalf("checkpoint %+v", cp)
		}
	})
}

// An analyzer stops; a new analyzer continues from the checkpoint and
// sees every event after it once. The backlog shows the pending work.
func TestRestartRecovery(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 1)
		w, _ := a.NewWriter(ingA, fastCfg)
		ids := appendAll(t, w, 50)
		w.Close(ctx)
		s := Stream{"ing-a", "boot-1"}
		now := time.Now()
		l, _ := a.Acquire(ctx, 0, anaX, time.Second, now)
		ms, _ := a.Committed(ctx, 0, s, 0, 2)
		seen := map[string]bool{}
		for _, m := range ms {
			evs, _ := a.Read(ctx, m)
			for _, ev := range evs {
				seen[ev.ID] = true
			}
			if err := a.Advance(ctx, l, s, m.Last, uint64(m.Events), time.Time{}, now); err != nil {
				t.Fatal(err)
			}
		}
		// The analyzer reads one more segment and stops before its
		// checkpoint: the segment stays pending.
		bl, err := a.Backlog(ctx, 0, s, 100)
		if err != nil || bl.Checkpoint != ms[1].Last || bl.Events != 50-len(seen) || bl.Oldest.IsZero() {
			t.Fatalf("backlog %+v %v", bl, err)
		}
		later := now.Add(time.Minute)
		l2, err := a.Acquire(ctx, 0, anaY, time.Second, later)
		if err != nil {
			t.Fatal(err)
		}
		cp, _ := a.Checkpoint(ctx, 0, s)
		rest, _ := a.Committed(ctx, 0, s, cp.Seq, 100)
		for _, m := range rest {
			evs, _ := a.Read(ctx, m)
			for _, ev := range evs {
				if seen[ev.ID] {
					t.Fatalf("event %s again after the checkpoint", ev.ID)
				}
				seen[ev.ID] = true
			}
			if err := a.Advance(ctx, l2, s, m.Last, uint64(m.Events), time.Time{}, later); err != nil {
				t.Fatal(err)
			}
		}
		if len(seen) != len(ids) {
			t.Fatalf("saw %d of %d events", len(seen), len(ids))
		}
		if bl, _ := a.Backlog(ctx, 0, s, 100); bl.Segments != 0 {
			t.Fatalf("backlog after all: %+v", bl)
		}
	})
}

// The retention removes only processed segments, never pending ones,
// also when they are old.
func TestRetention(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 1)
		w, _ := a.NewWriter(ingA, fastCfg)
		appendAll(t, w, 40)
		w.Close(ctx)
		s := Stream{"ing-a", "boot-1"}
		now := time.Now()
		l, _ := a.Acquire(ctx, 0, anaX, time.Hour, now)
		ms, _ := a.Committed(ctx, 0, s, 0, 100)
		half := ms[len(ms)/2-1]
		if err := a.Advance(ctx, l, s, half.Last, 0, time.Time{}, now); err != nil {
			t.Fatal(err)
		}
		if res, err := a.Expire(ctx, l, time.Hour, now); err != nil || res.Deleted != 0 {
			t.Fatalf("nothing old: %+v %v", res, err)
		}
		res, err := a.Expire(ctx, l, time.Minute, now.Add(10*time.Minute))
		if err != nil || res.Deleted != len(ms)/2 || res.Kept != 1 {
			t.Fatalf("expire: %+v %v (%d segments)", res, err, len(ms))
		}
		left, _ := a.Committed(ctx, 0, s, 0, 100)
		if len(left) != len(ms)-len(ms)/2 || left[0].First != half.Last+1 {
			t.Fatalf("left %d segments from %d", len(left), left[0].First)
		}
		// All processed: the stream goes, then its checkpoint.
		if err := a.Advance(ctx, l, s, ms[len(ms)-1].Last, 0, time.Time{}, now); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Expire(ctx, l, time.Minute, now.Add(10*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if streams, _ := a.Streams(ctx, 0); len(streams) != 0 {
			t.Fatalf("streams %+v", streams)
		}
		if cp, _ := a.Checkpoint(ctx, 0, s); cp.Seq != 0 {
			t.Fatalf("checkpoint of a removed stream: %+v", cp)
		}
		other, _ := a.Acquire(ctx, 0, anaY, time.Hour, now.Add(3*time.Hour))
		if _, err := a.Expire(ctx, l, time.Minute, now.Add(3*time.Hour)); !errors.Is(err, ErrLeaseLost) {
			t.Fatalf("expire without lease: %v (holder %+v)", err, other)
		}
	})
}

// A compaction that stops at any step leaves each event in the history
// exactly once, and the next run completes it.
func TestInterruptedCompaction(t *testing.T) {
	steps := map[string]func(op, key string) bool{
		"after the compacted segment": func(op, key string) bool {
			return op == "create" && strings.Contains(key, "/cmp/") && strings.HasSuffix(key, ".json")
		},
		"before the commit point": stateWrite(2), // the first one is the claim
		"while it removes the originals": func(op, key string) bool {
			return op == "delete" && strings.Contains(key, "/man/")
		},
	}
	for name, failAt := range steps {
		t.Run(name, func(t *testing.T) {
			forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
				t.Helper()
				a := open(t, st, 1)
				w, _ := a.NewWriter(ingA, fastCfg)
				ids := appendAll(t, w, 60)
				w.Close(ctx)
				s := Stream{"ing-a", "boot-1"}
				now := time.Now()
				l, _ := a.Acquire(ctx, 0, anaX, time.Hour, now)
				ms, _ := a.Committed(ctx, 0, s, 0, 100)
				if err := a.Advance(ctx, l, s, ms[len(ms)-2].Last, 0, time.Time{}, now); err != nil {
					t.Fatal(err)
				}
				lim := CompactLimits{MaxBytes: 1 << 20, MaxSegments: 3}
				st.SetFail(func(op, key string) error {
					if failAt(op, key) {
						return objstoretest.ErrInjected
					}
					return nil
				})
				// After the commit point the run counts its segments: a
				// full queue can put all eligible events in one run.
				total, _, err := a.Compact(ctx, l, s, lim, now)
				if err == nil {
					t.Fatal("no error at the failure")
				}
				if got := readAll(t, a); len(got) != len(ids) {
					t.Fatalf("history after the interruption: %d of %d events", len(got), len(ids))
				}
				st.SetFail(nil)
				for {
					n, _, err := a.Compact(ctx, l, s, lim, now)
					if err != nil {
						t.Fatal(err)
					}
					if n == 0 {
						break
					}
					total += n
				}
				if total == 0 {
					t.Fatal("nothing compacted")
				}
				if got := readAll(t, a); len(got) != len(ids) {
					t.Fatalf("history after compaction: %d of %d events", len(got), len(ids))
				}
				// The pending (last) segment is not compacted. A compaction
				// merges at least 2 segments, thus one processed segment can
				// stay before it, by the segment count of the run.
				left, _ := a.Committed(ctx, 0, s, 0, 100)
				if len(left) == 0 || len(left) > 2 || left[len(left)-1].Last != ms[len(ms)-1].Last {
					t.Fatalf("originals left: %+v", left)
				}
				// Compacted segments expire like originals.
				res, err := a.Expire(ctx, l, time.Minute, now.Add(time.Hour-time.Second))
				if err != nil || res.Deleted == 0 || res.Kept != 1 {
					t.Fatalf("expire: %+v %v", res, err)
				}
			})
		})
	}
}

// stateWrite matches the nth write of a compaction state and the later
// ones.
func stateWrite(nth int) func(op, key string) bool {
	var n atomic.Int32
	return func(op, key string) bool {
		if (op == "create" || op == "replace") && strings.Contains(key, "/cmpstate/") {
			return int(n.Add(1)) >= nth
		}
		return false
	}
}

// An old holder checks its lease, and just before it commits its
// compaction, a new holder takes the lease and starts to compact: it
// removes the compacted segment of the old holder (after the commit
// point, thus the rest of an interrupted run) and then fails. The commit
// of the old holder must fail, or the range would be in neither form.
func TestCompactionOfOldHolderIsFenced(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		old := open(t, st, 1)
		nst := &objstoretest.Faulty{Store: st.Store}
		next := open(t, nst, 1)
		w, _ := old.NewWriter(ingA, fastCfg)
		ids := appendAll(t, w, 60)
		w.Close(ctx)
		s := Stream{"ing-a", "boot-1"}
		now := time.Now()
		lo, _ := old.Acquire(ctx, 0, anaX, time.Hour, now)
		ms, _ := old.Committed(ctx, 0, s, 0, 100)
		if err := old.Advance(ctx, lo, s, ms[len(ms)-2].Last, 0, time.Time{}, now); err != nil {
			t.Fatal(err)
		}
		lim := CompactLimits{MaxBytes: 1 << 20, MaxSegments: 3}
		commit := stateWrite(2)
		var once sync.Once
		st.SetFail(func(op, key string) error {
			if commit(op, key) {
				once.Do(func() {
					ln, err := next.Acquire(ctx, 0, anaY, time.Hour, now.Add(2*time.Hour))
					if err != nil {
						t.Error(err)
						return
					}
					nst.SetFail(func(op, key string) error {
						if op == "create" && strings.Contains(key, "/cmp/") {
							return objstoretest.ErrInjected
						}
						return nil
					})
					if _, _, err := next.Compact(ctx, ln, s, lim, now.Add(2*time.Hour)); err == nil {
						t.Error("the new holder did not fail")
					}
					nst.SetFail(nil)
				})
			}
			return nil
		})
		if _, _, err := old.Compact(ctx, lo, s, lim, now); !errors.Is(err, ErrLeaseLost) {
			t.Fatalf("the old holder committed: %v", err)
		}
		st.SetFail(nil)
		if got := readAll(t, next); len(got) != len(ids) {
			t.Fatalf("history after the overlap: %d of %d events", len(got), len(ids))
		}
	})
}

// Events without a key share one segment at a time, and the segments go
// round over the partitions. The events of one Arrow stream stay in one.
func TestPlacement(t *testing.T) {
	st, err := objstore.NewFile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := open(t, st, 8)
	w, err := a.NewWriter(ingA, WriterConfig{MaxSegmentEvents: 10, MaxSegmentAge: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close(ctx)
	place := func(ev *ingest.Event) (int, *batch) {
		ev.Signal = model.Traces
		b, err := w.place(ev, []byte("x"))
		if err != nil {
			t.Fatal(err)
		}
		return ev.Partition, b
	}
	// The first event of a writer does not wait: the ager seals it at once.
	_, b := place(&ingest.Event{})
	<-b.done
	seen := map[int]bool{}
	for range 8 {
		first, b := place(&ingest.Event{})
		for range 9 {
			if p, _ := place(&ingest.Event{}); p != first {
				t.Errorf("one segment in the partitions %d and %d", first, p)
			}
		}
		<-b.done
		seen[first] = true
	}
	if len(seen) != 8 {
		t.Errorf("events in the partitions %v, want all 8", seen)
	}
	keyed := func() int {
		p, _ := place(&ingest.Event{Arrow: &ingest.ArrowSource{StreamID: "as-1"}})
		return p
	}
	first := keyed()
	for range 20 {
		if p := keyed(); p != first {
			t.Fatalf("one Arrow stream in the partitions %d and %d", first, p)
		}
	}
}

// Events without a key skip a partition whose commits wait, and use the
// next one when all wait.
func TestPlacementSkipsBusy(t *testing.T) {
	w := &Writer{parts: []*wpart{{p: 0}, {p: 1}, {p: 2}}}
	w.parts[1].inflight.Store(pipelineDepth)
	w.nextFree()
	if w.free != 2 {
		t.Errorf("partition %d, want 2", w.free)
	}
	w.parts[0].inflight.Store(pipelineDepth)
	w.parts[2].inflight.Store(pipelineDepth)
	w.nextFree()
	if w.free != 0 {
		t.Errorf("all busy: partition %d, want 0", w.free)
	}
}

// With a slow store, the writer groups the events into few segments and
// uploads them in parallel: the time is not one store latency for each
// event.
func TestSlowStore(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 1)
		st.SetDelay(40 * time.Millisecond)
		cfg := fastCfg
		cfg.MaxSegmentEvents = 1000
		w, _ := a.NewWriter(ingA, cfg)
		start := time.Now()
		appendAll(t, w, 300)
		took := time.Since(start)
		w.Close(ctx)
		segs := w.Stats.Segments.Load()
		if segs > 100 {
			t.Errorf("%d segments for 300 events: no group commit", segs)
		}
		// One latency per event would be 12 s.
		if took > 6*time.Second {
			t.Errorf("300 appends took %s", took)
		}
		st.SetDelay(0)
		if got := readAll(t, a); len(got) != 300 {
			t.Fatalf("%d events", len(got))
		}
	})
}

// BenchmarkAppend measures the durable appends per second to a folder,
// with many clients at the same time (as the receivers do).
func BenchmarkAppend(b *testing.B) {
	st, err := objstore.NewFile(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	a, err := Open(ctx, st, "default", 4)
	if err != nil {
		b.Fatal(err)
	}
	w, err := a.NewWriter(ingA, WriterConfig{MaxSegmentAge: 2 * time.Millisecond})
	if err != nil {
		b.Fatal(err)
	}
	payload := bytes.Repeat([]byte("x"), 1024)
	b.SetParallelism(16)
	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			ev := &ingest.Event{Signal: model.Traces, Canonical: payload}
			if err := w.Append(ctx, ev); err != nil {
				b.Error(err)
			}
		}
	})
	b.StopTimer()
	w.Close(ctx)
	b.ReportMetric(float64(w.Stats.Events.Load())/float64(max(w.Stats.Segments.Load(), 1)), "events/segment")
}

// A stream whose segments are all compacted stays in Streams, and the
// retention removes its compacted segments.
func TestExpireCompacted(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 1)
		w, _ := a.NewWriter(ingA, fastCfg)
		appendAll(t, w, 30)
		w.Close(ctx)
		s := Stream{"ing-a", "boot-1"}
		now := time.Now()
		l, _ := a.Acquire(ctx, 0, anaX, time.Hour, now)
		ms, _ := a.Committed(ctx, 0, s, 0, 100)
		if err := a.Advance(ctx, l, s, ms[len(ms)-1].Last, 30, time.Time{}, now); err != nil {
			t.Fatal(err)
		}
		if n, _, err := a.Compact(ctx, l, s, CompactLimits{MaxBytes: 1 << 20, MaxSegments: 100}, now); err != nil || n != len(ms) {
			t.Fatalf("compacted %d of %d: %v", n, len(ms), err)
		}
		if streams, _ := a.Streams(ctx, 0); len(streams) != 1 {
			t.Fatalf("streams after a full compaction: %+v", streams)
		}
		res, err := a.Expire(ctx, l, time.Minute, now.Add(10*time.Minute))
		if err != nil || res.Deleted != 1 {
			t.Fatalf("expire: %+v %v", res, err)
		}
		if h, _ := a.History(ctx, 0, s, 0, 10); len(h) != 0 {
			t.Fatalf("history after the retention: %d segments", len(h))
		}
	})
}

// The storage did the commit of a compaction, but the answer was a
// conflict (the S3 client repeated the write): the run is good, and the
// holder keeps its lease.
func TestCompactionWithLostAnswer(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 1)
		w, _ := a.NewWriter(ingA, fastCfg)
		ids := appendAll(t, w, 60)
		w.Close(ctx)
		s := Stream{"ing-a", "boot-1"}
		now := time.Now()
		l, err := a.Acquire(ctx, 0, anaX, time.Hour, now)
		if err != nil {
			t.Fatal(err)
		}
		ms, _ := a.Committed(ctx, 0, s, 0, 100)
		if err := a.Advance(ctx, l, s, ms[len(ms)-1].Last, 0, time.Time{}, now); err != nil {
			t.Fatal(err)
		}
		commit := stateWrite(2)
		st.SetLose(func(op, key string) error {
			if commit(op, key) {
				return objstore.ErrConflict
			}
			return nil
		})
		n, _, err := a.Compact(ctx, l, s, CompactLimits{MaxBytes: 1 << 20, MaxSegments: 3}, now)
		if err != nil || n < 2 {
			t.Fatalf("compacted %d segments, %v", n, err)
		}
		hist, err := a.History(ctx, 0, s, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		got := 0
		for _, m := range hist {
			got += m.Events
		}
		if got != len(ids) {
			t.Errorf("%d events in the history, want %d", got, len(ids))
		}
	})
}

// A slow holder whose check of the compacted segment fails must not delete
// it: a new holder can have the same range committed by then.
func TestCompactKeepsUncheckedSegment(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 1)
		w, _ := a.NewWriter(ingA, fastCfg)
		ids := appendAll(t, w, 30)
		w.Close(ctx)
		s, now := Stream{"ing-a", "boot-1"}, time.Now()
		l, _ := a.Acquire(ctx, 0, anaX, time.Hour, now)
		ms, _ := a.Committed(ctx, 0, s, 0, 100)
		if err := a.Advance(ctx, l, s, ms[len(ms)-1].Last, 0, time.Time{}, now); err != nil {
			t.Fatal(err)
		}
		lim := CompactLimits{MaxBytes: 1 << 20, MaxSegments: 100}
		cmpSegment := func(key string) bool { return strings.Contains(key, "/cmp/") && strings.HasSuffix(key, ".seg") }
		// The answer of the write is lost, and the check of the stored data fails.
		st.SetLose(func(_, key string) error {
			if cmpSegment(key) {
				return objstore.ErrExists
			}
			return nil
		})
		st.SetFail(func(op, key string) error {
			if op == "delete" && cmpSegment(key) {
				t.Errorf("deleted %s", key)
			}
			if op == "get" && cmpSegment(key) {
				return objstoretest.ErrInjected
			}
			return nil
		})
		if _, _, err := a.Compact(ctx, l, s, lim, now); err == nil {
			t.Fatal("no error")
		}
		st.SetLose(nil)
		st.SetFail(nil)
		if n, more, err := a.Compact(ctx, l, s, lim, now); err != nil || n != len(ms) || more {
			t.Fatalf("the next run: %d of %d segments, more %v, %v", n, len(ms), more, err)
		}
		if got := readAll(t, a); len(got) != len(ids) {
			t.Fatalf("history: %d of %d events", len(got), len(ids))
		}
	})
}

// Next reads the segments after a position by their keys, without a
// listing, and stops at the end of the stream.
func TestNext(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 1)
		w, err := a.NewWriter(Instance{ID: "ing-a", Boot: "boot-1"}, WriterConfig{MaxSegmentEvents: 1})
		if err != nil {
			t.Fatal(err)
		}
		const n = 40
		appendAll(t, w, n)
		w.Close(t.Context())
		s := Stream{Ingestor: "ing-a", Boot: "boot-1"}
		all, err := a.Committed(t.Context(), 0, s, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		last := all[len(all)-1].Last
		lists := 0
		st.SetFail(func(op, _ string) error {
			if op == "list" {
				lists++
			}
			return nil
		})
		for _, c := range []struct {
			after uint64
			limit int
		}{{1, 100}, {1, 7}, {3, 1}, {last - 1, 5}, {last, 5}} {
			got, err := a.Next(t.Context(), 0, s, c.after, c.limit)
			if err != nil {
				t.Fatal(err)
			}
			if want := min(c.limit, int(last-c.after)); len(got) != want {
				t.Errorf("Next(%d, %d) gives %d segments, want %d", c.after, c.limit, len(got), want)
			}
			for i, m := range got {
				if m.First != c.after+uint64(i)+1 {
					t.Errorf("Next(%d, %d)[%d] is segment %d", c.after, c.limit, i, m.First)
				}
			}
		}
		if lists != 0 {
			t.Errorf("%d listings", lists)
		}
		if got, err := a.Next(t.Context(), 0, s, 0, 3); err != nil || len(got) != 3 || lists != 1 {
			t.Errorf("Next from 0: %d segments, %d listings, %v", len(got), lists, err)
		}
		st.SetFail(func(string, string) error { return objstoretest.ErrInjected })
		if _, err := a.Next(t.Context(), 0, s, 1, 3); !errors.Is(err, objstoretest.ErrInjected) {
			t.Errorf("a failed read gives %v", err)
		}
	})
}

// The writer knows its backlog without a list of the archive, and reads only
// the checkpoints of the partitions where something waits.
func TestWriterProgress(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 2)
		w, err := a.NewWriter(Instance{ID: "ing-a", Boot: "boot-1"}, WriterConfig{MaxSegmentEvents: 1})
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close(t.Context())
		if ps, err := w.Progress(t.Context()); err != nil || ps == nil || len(ps) != 0 {
			t.Errorf("before the first segment: %v %v, want an empty list", ps, err)
		}
		appendAll(t, w, 6)
		s := Stream{Ingestor: "ing-a", Boot: "boot-1"}
		same := func(what string) {
			t.Helper()
			ps, err := w.Progress(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			events := 0
			for _, p := range ps {
				want, err := a.Backlog(t.Context(), p.Partition, s, 100)
				if err != nil {
					t.Fatal(err)
				}
				got := p.Backlog(s)
				events += got.Events
				if !got.Oldest.Equal(want.Oldest.Truncate(time.Millisecond)) {
					t.Errorf("%s: partition %d: oldest %v, the archive has %v", what, p.Partition, got.Oldest, want.Oldest)
				}
				got.Oldest = want.Oldest
				if got != want {
					t.Errorf("%s: partition %d: %+v, the archive has %+v", what, p.Partition, got, want)
				}
			}
			if all := map[string]int{"new": 6, "some processed": 5, "all processed": 0}[what]; events != all {
				t.Errorf("%s: %d events wait, want %d", what, events, all)
			}
		}
		same("new")
		leases := make([]*Lease, 0, 2)
		for p := range 2 {
			l, err := a.Acquire(t.Context(), p, Instance{ID: "an", Boot: "b"}, time.Hour, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			leases = append(leases, l)
		}
		ps, _ := w.Progress(t.Context())
		move := func(p Progress, seq int) {
			if err := a.Advance(t.Context(), leases[p.Partition], s, uint64(seq), 1, time.Time{}, time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		move(ps[0], 1)
		same("some processed")
		for _, p := range ps {
			move(p, p.Segments)
		}
		same("all processed")
		st.SetFail(func(string, string) error { return objstoretest.ErrInjected })
		if _, err := w.Progress(t.Context()); err != nil {
			t.Errorf("Progress reads the storage without a backlog: %v", err)
		}
		st.SetFail(nil)
		appendAll(t, w, 1)
		st.SetFail(func(string, string) error { return objstoretest.ErrInjected })
		ps, err = w.Progress(t.Context())
		if !errors.Is(err, objstoretest.ErrInjected) || ps[0].Segments+ps[len(ps)-1].Segments == 0 {
			t.Errorf("without the storage: %+v %v, want the backlog and the error", ps, err)
		}
		st.SetFail(nil)
	})
}

// A long backlog keeps its memory small. Its counts stay exact at the ends of
// the runs, and never too small between them.
func TestTailIsBounded(t *testing.T) {
	var tl tail
	const n = 10 * maxRuns
	for i := range n {
		seq := uint64(i + 1)
		tl.add(Manifest{Last: seq, Bytes: 2, Signals: map[string]int{"logs": 1}, FirstReceived: time.Unix(int64(seq), 0)})
	}
	if len(tl.runs) > maxRuns {
		t.Fatalf("%d runs", len(tl.runs))
	}
	for cp := uint64(0); cp <= n; cp += 7 {
		tl.moved(cp)
		p, ok := tl.progress(0)
		left := n - int(cp)
		if !ok || p.Segments != left || p.Events < left || p.Events > left+n/100 || p.Bytes != int64(2*p.Events) {
			t.Fatalf("checkpoint %d: %+v, want %d", cp, p, left)
		}
		if p.Oldest.After(time.Unix(int64(cp)+1, 0)) {
			t.Fatalf("checkpoint %d: oldest %v is too new", cp, p.Oldest)
		}
	}
	tl.moved(n)
	if p, _ := tl.progress(0); p.Segments+p.Events != 0 || !p.Oldest.IsZero() {
		t.Errorf("at the end: %+v", p)
	}
}

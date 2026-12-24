package archive

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
)

var kafka = Stream{Ingestor: KafkaStream, Boot: "topic-1"}

func tailArchive(t *testing.T) (*Archive, *objstoretest.Faulty) {
	t.Helper()
	st, err := objstore.NewFile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &objstoretest.Faulty{Store: st}
	return open(t, f, 1), f
}

func TestCheckLog(t *testing.T) {
	a, _ := tailArchive(t)
	for _, c := range []struct {
		topic string
		bad   bool
	}{{"", false}, {"events", false}, {"events", false}, {"", true}, {"other", true}} {
		if err := a.CheckLog(t.Context(), c.topic); errors.Is(err, ErrOtherLog) != c.bad || (err != nil) != c.bad {
			t.Errorf("topic %q: %v", c.topic, err)
		}
	}
}

// testTail opens the tail of a new owner at the time now: the lease of the
// owner before it lasts one minute.
func (a *Archive) testTail(t *testing.T, owner string, now time.Time) (*Tail, *Lease) {
	t.Helper()
	l, err := a.Acquire(t.Context(), 0, Instance{ID: owner, Boot: "b"}, time.Minute, now)
	if err != nil || l == nil {
		t.Fatalf("lease: %v %v", l, err)
	}
	tail, err := a.OpenTail(t.Context(), l, kafka, func(Manifest) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tail.cancel() })
	return tail, l
}

// add adds the events from first to last with size bytes each.
func (t *Tail) add(first, last uint64, size int) {
	for seq := first; seq <= last; seq++ {
		ev := &ingest.Event{
			Version: ingest.Version, ID: fmt.Sprint("ev-", seq), Signal: model.Logs, Received: time.Now(), Tenant: "default",
			Protocol: ingest.ProtocolOTLP, Canonical: []byte(strings.Repeat("x", size)), Ingestor: "ing", Boot: "b",
		}
		t.Add(seq, ev, ev.Marshal(), time.Now())
	}
}

// history reads the archived events as the ids of their sequence.
func (a *Archive) history(t *testing.T) (ids []string, ms []Manifest) {
	t.Helper()
	ms, err := a.History(t.Context(), 0, kafka, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		evs, err := a.Read(t.Context(), m)
		if err != nil || len(evs) != m.Events || m.Signals["logs"] != m.Events {
			t.Fatalf("segment %+v has %d events, %v", m, len(evs), err)
		}
		for _, ev := range evs {
			ids = append(ids, ev.ID)
		}
	}
	return ids, ms
}

func (a *Archive) waitFor(t *testing.T, last uint64) {
	t.Helper()
	for range 500 {
		if st, err := a.compactState(t.Context(), 0, kafka); err == nil && st.Last >= last {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the archive does not get event %d", last)
}

// The tail writes segments by size and age, each with more than one chunk,
// and the next owner goes on after the last committed one.
func TestTail(t *testing.T) {
	a, _ := tailArchive(t)
	tail, _ := a.testTail(t, "ana-1", time.Now())
	tail.add(1, 30, 100_000) // 3 MB: more than one chunk
	if !tail.Seal(1<<20, time.Hour, time.Now()) || tail.Size() != 0 {
		t.Error("the full segment stays open")
	}
	tail.add(20, 32, 10) // 20 to 30 are there
	tail.Seal(1<<20, time.Hour, time.Now())
	if tail.Size() == 0 || tail.Last() != 32 {
		t.Errorf("size %d, last %d", tail.Size(), tail.Last())
	}
	tail.Seal(1<<20, time.Hour, time.Now().Add(2*time.Hour))
	a.waitFor(t, 32)
	tail.add(33, 40, 10) // never sealed
	tail.Close()

	next, l := a.testTail(t, "ana-2", time.Now().Add(time.Hour))
	if next.Last() != 32 {
		t.Errorf("the next owner starts after %d", next.Last())
	}
	next.add(33, 41, 10)
	next.Seal(1, 0, time.Now())
	a.waitFor(t, 41)
	ids, ms := a.history(t)
	if len(ms) != 3 || len(ids) != 41 || ids[0] != "ev-1" || ids[40] != "ev-41" {
		t.Errorf("history: %d segments, events %v", len(ms), ids)
	}

	// The retention removes only processed segments, and keeps the
	// checkpoint: it is the position in Kafka.
	now := time.Now().Add(time.Hour)
	if err := a.Advance(t.Context(), l, kafka, 32, 32, now, now); err != nil {
		t.Fatal(err)
	}
	if err := a.Renew(t.Context(), l, 3*time.Hour, now); err != nil {
		t.Fatal(err)
	}
	res, err := a.Expire(t.Context(), l, time.Hour, now.Add(2*time.Hour))
	if err != nil || res.Deleted != 2 || res.Kept != 1 {
		t.Errorf("expired %+v, %v", res, err)
	}
	if err := a.Advance(t.Context(), l, kafka, 41, 9, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Expire(t.Context(), l, time.Hour, now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if cp, err := a.Checkpoint(t.Context(), 0, kafka); err != nil || cp.Seq != 41 {
		t.Errorf("checkpoint after the retention %+v, %v", cp, err)
	}
}

// An owner that lost its lease cannot commit any more.
func TestTailFenced(t *testing.T) {
	a, _ := tailArchive(t)
	old, _ := a.testTail(t, "ana-1", time.Now())
	old.add(1, 5, 10)
	next, _ := a.testTail(t, "ana-2", time.Now().Add(time.Hour))
	next.add(1, 7, 10)
	next.Seal(1, 0, time.Now())
	a.waitFor(t, 7)
	old.Seal(1, 0, time.Now())
	for i := 0; !old.Lost(); i++ {
		if i > 500 {
			t.Fatal("the old owner does not see its loss")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if ids, ms := a.history(t); len(ms) != 1 || len(ids) != 7 {
		t.Errorf("history: %d segments, events %v", len(ms), ids)
	}
}

// While the storage is down, the tail takes one segment more and then tells
// the caller to wait. Nothing is lost.
func TestTailStorageDown(t *testing.T) {
	a, st := tailArchive(t)
	tail, _ := a.testTail(t, "ana-1", time.Now())
	st.SetFail(func(op, _ string) error {
		if op == "create" || op == "put" || op == "replace" {
			return errors.New("storage down")
		}
		return nil
	})
	ok, n := true, uint64(0)
	for i := 0; ok && i < 10; i++ {
		n++
		tail.add(n, n, 10)
		ok = tail.Seal(1, 0, time.Now())
		time.Sleep(20 * time.Millisecond)
	}
	if ok || tail.Lost() {
		t.Fatalf("sealed %v, lost %v", ok, tail.Lost())
	}
	st.SetFail(nil)
	a.waitFor(t, n-1)
	tail.Seal(1, 0, time.Now())
	a.waitFor(t, n)
	if ids, _ := a.history(t); len(ids) != int(n) {
		t.Errorf("%d of %d events", len(ids), n)
	}
}

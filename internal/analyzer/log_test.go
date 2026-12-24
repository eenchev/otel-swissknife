package analyzer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/kafkalog"
	"github.com/eenchev/otel-swissknife/internal/kafkalog/kafkalogtest"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// kafkaFixture is a fixture with a Kafka log.
type kafkaFixture struct {
	*fixture
	brokers *kfake.Cluster
	l       *kafkalog.Log
	w       *kafkalog.Writer
}

func newKafkaFixture(t *testing.T, partitions int) *kafkaFixture {
	t.Helper()
	f := &kafkaFixture{fixture: newFixture(t, partitions), brokers: kafkalogtest.Brokers(t, partitions)}
	f.l = kafkalogtest.Open(t, f.brokers, partitions, nil)
	var err error
	if f.w, err = f.l.NewWriter(f.ar, ingB, kafkalog.WriterConfig{MaxPendingBytes: 64 << 20, MaxEventBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.w.Close(context.Background()) })
	return f
}

// send writes n events to Kafka, one after the other: they are in the order
// of the ids.
func (f *kafkaFixture) send(t *testing.T, n int) (ids []string) {
	t.Helper()
	for i := range n {
		ev := event()
		ev.Canonical = fmt.Appendf(nil, "payload-%d", i)
		if err := f.w.Append(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, ev.ID)
	}
	return ids
}

// analyzer makes an analyzer that commits and archives at each step.
func (f *kafkaFixture) analyzer(t *testing.T, id archive.Instance, h Handler, r Results) *Analyzer {
	t.Helper()
	rd, err := f.l.NewReader()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rd.Close)
	a := New(f.ar, id, h, Config{
		Poll: 20 * time.Millisecond, CommitEvery: time.Nanosecond, ArchiveEvery: time.Nanosecond, Results: r,
		Log: rd, LogTopic: f.l,
	})
	t.Cleanup(func() {
		for p := range a.logs {
			a.dropLog(p)
		}
	})
	return a
}

// until steps the analyzer until ok, at the time that it has at least.
func until(t *testing.T, a *Analyzer, what string, ok func() bool, shift ...time.Duration) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); !ok(); {
		if time.Now().After(end) {
			t.Fatalf("%s: not in time", what)
		}
		now := time.Now()
		for _, d := range shift {
			now = now.Add(d)
		}
		a.Step(t.Context(), now)
	}
}

// archived reads the ids of the archived events of partition p.
func (f *kafkaFixture) archived(t *testing.T, p int) (ids []string) {
	t.Helper()
	ms, err := f.ar.History(t.Context(), p, f.l.Stream(), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		evs, err := f.ar.Read(t.Context(), m)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range evs {
			ids = append(ids, ev.ID)
		}
	}
	return ids
}

func (f *kafkaFixture) checkpoint(t *testing.T, p int) archive.Checkpoint {
	t.Helper()
	cp, err := f.ar.Checkpoint(t.Context(), p, f.l.Stream())
	if err != nil {
		t.Fatal(err)
	}
	return cp
}

func (h *handler) ids() (out []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, ev := range h.events {
		out = append(out, ev.ID)
	}
	return out
}

// sorted is a sorted copy: the handler works in parallel.
func sorted(ids []string) []string { return slices.Sorted(slices.Values(ids)) }

// The events of Kafka go to the handler and to the archive, then the
// checkpoint moves. The segments that the storage still has go first through
// the same handler.
func TestKafkaLog(t *testing.T) {
	f := newKafkaFixture(t, 2)
	old := f.write(t, 12)
	ids := f.send(t, 20)
	h := &handler{}
	a := f.analyzer(t, anaX, h, newResults())
	until(t, a, "all events", func() bool { return h.count() == 32 && f.checkpointed(t) == 32 })
	if !slices.Equal(sorted(h.ids()), sorted(append(old, ids...))) {
		t.Error("the handler got other events")
	}
	var got []string
	until(t, a, "the archive", func() bool {
		got = append(f.archived(t, 0), f.archived(t, 1)...)
		return len(got) == 20 && a.Stats.Archived.Load() > 0
	})
	if !slices.Equal(sorted(got), sorted(ids)) || a.Stats.Archived.Load() == 0 {
		t.Errorf("archived %d events in %d segments", len(got), a.Stats.Archived.Load())
	}
	if h.detected != 32 || a.Stats.Missed.Load() != 0 || a.Stats.Errors.Load() != 0 {
		t.Errorf("detected %d, missed %d, errors %d", h.detected, a.Stats.Missed.Load(), a.Stats.Errors.Load())
	}
	if bs, err := f.l.Backlogs(t.Context(), []archive.Checkpoint{f.checkpoint(t, 0), f.checkpoint(t, 1)}); err != nil ||
		bs[0].Events+bs[1].Events != 0 {
		t.Errorf("backlog %+v, %v", bs, err)
	}
}

// A crash between two saves: the captures and findings are saved, the
// checkpoint is not. The next owner reads the events again, and the detectors
// do not count them twice.
func TestKafkaCrashBeforeCheckpoint(t *testing.T) {
	f := newKafkaFixture(t, 1)
	f.send(t, 10)
	r, h := newResults(), &handler{}
	f.st.SetFail(failing("create replace", "/cp/"))
	a := f.analyzer(t, anaX, h, r)
	until(t, a, "the first owner", func() bool { return h.synced == 10 && r.marks[0][f.l.Stream()] == 10 })
	f.st.SetFail(nil)
	if cp := f.checkpoint(t, 0); cp.Seq != 0 {
		t.Fatalf("checkpoint %+v", cp)
	}
	f.send(t, 5)

	h2 := &handler{}
	b := f.analyzer(t, anaY, h2, r)
	until(t, b, "the next owner", func() bool { return f.checkpoint(t, 0).Seq == 15 }, time.Minute)
	if h2.count() != 15 || h2.detected != 5 {
		t.Errorf("handled %d, detected %d; want 15 and only the 5 new ones", h2.count(), h2.detected)
	}
}

// The archive is behind the checkpoint: the next owner reads the processed
// events again only for the archive.
func TestKafkaArchiveBehind(t *testing.T) {
	f := newKafkaFixture(t, 1)
	ids := f.send(t, 10)
	f.st.SetFail(failing("create", "/cmp/"))
	r := newResults()
	a := f.analyzer(t, anaX, &handler{}, r)
	until(t, a, "the first owner", func() bool { return f.checkpoint(t, 0).Seq == 10 })
	f.st.SetFail(nil)
	a.dropLog(0) // the crash
	if got := f.archived(t, 0); len(got) != 0 {
		t.Fatalf("archived %v", got)
	}
	h := &handler{}
	b := f.analyzer(t, anaY, h, r)
	until(t, b, "the archive", func() bool { return len(f.archived(t, 0)) == 10 }, time.Minute)
	if !slices.Equal(f.archived(t, 0), ids) || h.count() != 0 {
		t.Errorf("archived %d events, handled %d again", len(f.archived(t, 0)), h.count())
	}
	if m := r.marks[0][f.l.Stream()]; m != 10 {
		t.Errorf("the mark moved back to %d", m)
	}
}

// The archive is ahead of the checkpoint: the next owner processes the
// events, and archives none twice.
func TestKafkaArchiveAhead(t *testing.T) {
	f := newKafkaFixture(t, 1)
	ids := f.send(t, 10)
	h := &handler{failSync: true}
	a := f.analyzer(t, anaX, h, newResults())
	until(t, a, "the archive", func() bool { return len(f.archived(t, 0)) == 10 })
	if cp := f.checkpoint(t, 0); cp.Seq != 0 {
		t.Fatalf("the checkpoint moved before the save: %+v", cp)
	}
	h2 := &handler{}
	b := f.analyzer(t, anaY, h2, newResults())
	until(t, b, "the events", func() bool { return f.checkpoint(t, 0).Seq == 10 }, time.Minute)
	ids = append(ids, f.send(t, 1)...)
	until(t, b, "one more", func() bool { return len(f.archived(t, 0)) == 11 }, time.Minute)
	if h2.count() != 11 || !slices.Equal(f.archived(t, 0), ids) {
		t.Errorf("handled %d, archived %d", h2.count(), len(f.archived(t, 0)))
	}
}

// Two analyzers at the same time: each partition has one owner, and each
// event goes to one of them. When one stops, the other one takes over.
func TestKafkaTwoOwners(t *testing.T) {
	f := newKafkaFixture(t, 4)
	hx, hy := &handler{}, &handler{}
	r := newResults()
	x, y := f.analyzer(t, anaX, hx, r), f.analyzer(t, anaY, hy, r)
	p := &peers{}
	p.set(2)
	x.cfg.Peers, y.cfg.Peers = p.count, p.count
	x.cfg.LeaseTTL, y.cfg.LeaseTTL = time.Second, time.Second
	ctxX, stopX := context.WithCancel(t.Context())
	ctxY, stopY := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() { x.Run(ctxX) })
	wg.Go(func() { y.Run(ctxY) })
	defer func() { stopX(); stopY(); wg.Wait() }()
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: x %d, y %d", what, hx.count(), hy.count())
			}
		}
	}
	wait("both have partitions", func() bool { return x.Stats.Leases.Load() == 2 && y.Stats.Leases.Load() == 2 })
	ids := f.send(t, 200)
	wait("the first events", func() bool { return hx.count()+hy.count() == 200 })
	stopX()
	p.set(1)
	ids = append(ids, f.send(t, 200)...)
	wait("the rest", func() bool { return hx.count()+hy.count() == 400 })
	if !slices.Equal(sorted(append(hx.ids(), hy.ids()...)), sorted(ids)) {
		t.Error("lost or repeated events")
	}
}

// deleteBefore removes the first records of partition 0, as the retention of
// the topic does.
func (f *kafkaFixture) deleteBefore(t *testing.T, n int64) {
	t.Helper()
	cl, err := kgo.NewClient(kgo.SeedBrokers(f.brokers.ListenAddrs()...))
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	var os kadm.Offsets
	os.AddOffset(kafkalogtest.Topic, 0, n, -1)
	rs, err := kadm.NewClient(cl).DeleteRecords(t.Context(), os)
	if err == nil {
		err = rs.Error()
	}
	if err != nil {
		t.Fatal(err)
	}
}

// Kafka removed records that nobody processed: the analyzer goes on with the
// first one that is there, and counts the loss.
func TestKafkaMissedRecords(t *testing.T) {
	f := newKafkaFixture(t, 1)
	f.send(t, 10)
	f.deleteBefore(t, 4)
	h := &handler{}
	a := f.analyzer(t, anaX, h, newResults())
	until(t, a, "the rest", func() bool { return f.checkpoint(t, 0).Seq == 10 })
	if h.count() != 6 || a.Stats.Missed.Load() != 4 {
		t.Errorf("handled %d, missed %d", h.count(), a.Stats.Missed.Load())
	}
	// The same while the analyzer reads: it cannot go on, and starts again.
	a.cfg.Log.Stop(0)
	a.cfg.Log.Start(0, 50) // Kafka does not have this record
	f.send(t, 1)
	until(t, a, "the next record", func() bool { return h.count() == 7 })
}

// A bad record does not stop the partition.
func TestKafkaBadRecord(t *testing.T) {
	f := newKafkaFixture(t, 1)
	cl, err := kgo.NewClient(kgo.SeedBrokers(f.brokers.ListenAddrs()...))
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if err := cl.ProduceSync(t.Context(), &kgo.Record{Topic: kafkalogtest.Topic, Value: []byte("junk")}).FirstErr(); err != nil {
		t.Fatal(err)
	}
	f.send(t, 2)
	h := &handler{}
	a := f.analyzer(t, anaX, h, newResults())
	until(t, a, "the good records", func() bool { return f.checkpoint(t, 0).Seq == 3 && len(f.archived(t, 0)) == 2 })
	if h.count() != 2 || a.Stats.Failed.Load() != 1 {
		t.Errorf("handled %d, failed %d", h.count(), a.Stats.Failed.Load())
	}
}

// The payload of a large event is in the storage: a storage error handles no
// event twice, and the retention removes the payload with the event.
func TestKafkaLargeEvent(t *testing.T) {
	f := newKafkaFixture(t, 1)
	big := &ingest.Event{
		Signal: model.Logs, Protocol: ingest.ProtocolOTLP, Received: time.Now(), Items: 1,
		Canonical: []byte(strings.Repeat("0123456789", 300_000)),
	}
	if err := f.w.Append(t.Context(), event()); err != nil {
		t.Fatal(err)
	}
	if err := f.w.Append(t.Context(), big); err != nil {
		t.Fatal(err)
	}
	f.st.SetFail(failing("get", "/payloads/"))
	h := &handler{}
	a := f.analyzer(t, anaX, h, newResults())
	until(t, a, "an error", func() bool { return a.Stats.Errors.Load() > 0 })
	f.st.SetFail(nil)
	until(t, a, "both events", func() bool { return f.checkpoint(t, 0).Seq == 2 && len(f.archived(t, 0)) == 2 })
	if h.count() != 2 || len(h.events[0].Canonical)+len(h.events[1].Canonical) < 3_000_000 {
		t.Errorf("handled %d", h.count())
	}
	ms, err := f.ar.History(t.Context(), 0, f.l.Stream(), 0, 10)
	if err != nil || ms[len(ms)-1].Offloaded != 1 {
		t.Errorf("segments %+v, %v", ms, err)
	}
}

// The delivery results come after their events, also from Kafka.
func TestKafkaDeliveries(t *testing.T) {
	f := newKafkaFixture(t, 1)
	id := f.send(t, 1)[0]
	if err := f.w.AppendDeliveries(t.Context(), 0, []flow.Delivery{{EventID: id}}); err != nil {
		t.Fatal(err)
	}
	h := &handler{}
	a := f.analyzer(t, anaX, h, newResults())
	until(t, a, "the results", func() bool { return f.checkpoint(t, 0).Seq == 2 })
	if !slices.Equal(h.delivered, []string{id}) || len(h.early) != 0 {
		t.Errorf("delivered %v, early %v", h.delivered, h.early)
	}
}

// The brokers are away: the analyzer keeps its leases and goes on later.
func TestKafkaDown(t *testing.T) {
	f := newKafkaFixture(t, 1)
	f.send(t, 3)
	h := &handler{}
	a := f.analyzer(t, anaX, h, newResults())
	var down atomic.Bool
	down.Store(true)
	f.brokers.Control(func(kmsg.Request) (kmsg.Response, error, bool) {
		f.brokers.KeepControl()
		return nil, errors.New("down"), down.Load()
	})
	a.cfg.StepTimeout = 300 * time.Millisecond
	until(t, a, "an error", func() bool { return a.Stats.Errors.Load() > 0 })
	if h.count() != 0 || a.Stats.LeasesLost.Load() != 0 {
		t.Errorf("handled %d, leases lost %d", h.count(), a.Stats.LeasesLost.Load())
	}
	down.Store(false)
	until(t, a, "the events", func() bool { return f.checkpoint(t, 0).Seq == 3 })
}

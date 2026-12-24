package kafkalog_test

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

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/kafkalog"
	"github.com/eenchev/otel-swissknife/internal/kafkalog/kafkalogtest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/objstore"
)

const partitions = 4

type rig struct {
	brokers *kfake.Cluster
	ar      *archive.Archive
	l       *kafkalog.Log
}

func newRig(t *testing.T, c objstore.Cipher) *rig {
	t.Helper()
	st, err := objstore.NewFile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{brokers: kafkalogtest.Brokers(t, partitions)}
	if r.ar, err = archive.Open(t.Context(), st, "default", partitions); err != nil {
		t.Fatal(err)
	}
	r.l = kafkalogtest.Open(t, r.brokers, partitions, c)
	return r
}

func (r *rig) writer(t *testing.T, cfg kafkalog.WriterConfig) *kafkalog.Writer {
	t.Helper()
	if cfg.MaxPendingBytes == 0 {
		cfg.MaxPendingBytes = 64 << 20
	}
	if cfg.MaxEventBytes == 0 {
		cfg.MaxEventBytes = 16 << 20
	}
	w, err := r.l.NewWriter(r.ar, archive.Instance{ID: "ing", Boot: "boot"}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		w.Close(ctx)
	})
	return w
}

func event(payload string) *ingest.Event {
	return &ingest.Event{
		Signal: model.Traces, Protocol: ingest.ProtocolOTLP, Received: time.Now().Truncate(time.Millisecond),
		Canonical: []byte(payload), Items: 1,
	}
}

// read returns the records of partition p after the sequence number after.
func (r *rig) read(t *testing.T, p int, after uint64, n int) (out []kafkalog.Record) {
	t.Helper()
	rd, err := r.l.NewReader()
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	rd.Start(p, after)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for len(out) < n && ctx.Err() == nil {
		for _, b := range rd.Poll(ctx) {
			if b.Partition != p || b.Err != nil {
				t.Fatalf("batch of partition %d: %v", b.Partition, b.Err)
			}
			out = append(out, b.Records...)
		}
	}
	if len(out) != n {
		t.Fatalf("read %d records, want %d", len(out), n)
	}
	return out
}

func TestOpenChecksTheTopic(t *testing.T) {
	b := kafkalogtest.Brokers(t, partitions)
	open := func(topic string, n int) error {
		c := kafkalogtest.Config(b)
		c.Topic = topic
		_, err := kafkalog.Open(t.Context(), c, n, nil)
		return err
	}
	if err := open("missing", partitions); !errors.Is(err, kerr.UnknownTopicOrPartition) {
		t.Errorf("missing topic: %v", err)
	}
	if err := open(kafkalogtest.Topic, 8); err == nil || !strings.Contains(err.Error(), "must be equal") {
		t.Errorf("other partitions: %v", err)
	}
	bad := kafkalogtest.Config(b)
	bad.Brokers = []string{"no port:x:y"}
	if _, err := kafkalog.Open(t.Context(), bad, partitions, nil); err == nil {
		t.Error("a bad broker address opened")
	}
}

func TestWriteAndRead(t *testing.T) {
	r := newRig(t, nil)
	w := r.writer(t, kafkalog.WriterConfig{})
	const n = 50
	parts, ids := make([]int, n), sync.Map{}
	var queued atomic.Int32
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			ev := event(fmt.Sprint("payload-", i))
			ev.Queued = func() { queued.Add(1) }
			if err := w.Append(t.Context(), ev); err != nil {
				t.Error(err)
			}
			parts[i] = ev.Partition
			ids.Store(ev.ID, string(ev.Canonical))
		})
	}
	wg.Wait()
	count := map[int]int{}
	for _, p := range parts {
		count[p]++
	}
	bs, err := r.l.Backlogs(t.Context(), make([]archive.Checkpoint, partitions))
	if err != nil {
		t.Fatal(err)
	}
	for p, want := range count {
		if b := bs[p]; b.Events != want || b.Stream != r.l.Stream() || time.Since(b.Oldest) > time.Minute {
			t.Errorf("backlog of partition %d: %+v, want %d events", p, b, want)
		}
		recs := r.read(t, p, 0, want)
		for i, rec := range recs {
			got, ok := ids.Load(rec.Event.ID)
			if rec.Err != nil || rec.Seq != uint64(i+1) || !ok || got != string(rec.Event.Canonical) {
				t.Errorf("record %d of partition %d: %+v", i, p, rec)
			}
		}
		// The reader and the backlog start after a position.
		if want < 2 {
			continue
		}
		if again := r.read(t, p, uint64(want-1), 1); again[0].Seq != uint64(want) {
			t.Errorf("read after %d gives %d", want-1, again[0].Seq)
		}
	}
	if queued.Load() != n || w.Stats.Events.Load() != n || w.Stats.Pending.Load() != 0 {
		t.Errorf("queued %d, events %d, pending %d", queued.Load(), w.Stats.Events.Load(), w.Stats.Pending.Load())
	}
}

func TestBacklogAfterCheckpoint(t *testing.T) {
	r := newRig(t, nil)
	w := r.writer(t, kafkalog.WriterConfig{})
	evs := make([]*ingest.Event, 0, 3)
	for range 3 {
		time.Sleep(3 * time.Millisecond) // Kafka has milliseconds
		ev := event("x")
		ev.Received = time.Now().Add(-time.Hour) // the age of an event does not matter
		if err := w.Append(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
		evs = append(evs, ev)
	}
	p := evs[0].Partition
	cps := make([]archive.Checkpoint, partitions)
	recs := r.read(t, p, 0, 3)
	cps[p].Seq, cps[p].Received = 1, recs[0].Time
	bs, err := r.l.Backlogs(t.Context(), cps)
	if err != nil {
		t.Fatal(err)
	}
	if b := bs[p]; b.Events != 2 || !b.Oldest.Equal(recs[1].Time) {
		t.Errorf("backlog %+v, want 2 events since %s", b, recs[1].Time)
	}
	cps[p].Seq = 3
	if bs, err = r.l.Backlogs(t.Context(), cps); err != nil || bs[p].Events != 0 || !bs[p].Oldest.IsZero() {
		t.Errorf("backlog without events %+v, %v", bs[p], err)
	}
}

// xor is a cipher that the test can see through.
type xor struct{}

func (xor) Seal(b []byte) ([]byte, error) { return append([]byte("sealed"), flip(b)...), nil }
func (xor) Open(b []byte) ([]byte, error) {
	b, ok := bytes.CutPrefix(b, []byte("sealed"))
	if !ok {
		return nil, errors.New("not sealed")
	}
	return flip(b), nil
}
func (xor) Overhead() int { return 6 }

func flip(b []byte) []byte {
	out := make([]byte, len(b))
	for i := range b {
		out[i] = b[i] ^ 0x55
	}
	return out
}

func TestEncryption(t *testing.T) {
	r := newRig(t, xor{})
	w := r.writer(t, kafkalog.WriterConfig{})
	ev := event("a secret")
	if err := w.Append(t.Context(), ev); err != nil {
		t.Fatal(err)
	}
	if got := r.read(t, ev.Partition, 0, 1)[0]; got.Err != nil || string(got.Event.Canonical) != "a secret" {
		t.Errorf("record %+v", got)
	}
	// A reader without the key gets no event.
	r.l = kafkalogtest.Open(t, r.brokers, partitions, nil)
	if got := r.read(t, ev.Partition, 0, 1)[0]; got.Err == nil || !bytes.HasPrefix(got.Data, []byte("sealed")) {
		t.Errorf("record without the key %+v", got)
	}
}

// The payload of an event that is too large for the topic goes to the
// shared storage.
func TestLargeEvent(t *testing.T) {
	r := newRig(t, nil)
	w := r.writer(t, kafkalog.WriterConfig{})
	want := strings.Repeat("0123456789abcdef", 200_000)
	ev := event(want)
	if err := w.Append(t.Context(), ev); err != nil {
		t.Fatal(err)
	}
	got := r.read(t, ev.Partition, 0, 1)[0]
	if got.Err != nil || got.Event.CanonicalRef == nil || len(got.Data) > 10_000 {
		t.Fatalf("record of %d bytes, %+v, %v", len(got.Data), got.Event.CanonicalRef, got.Err)
	}
	if err := r.ar.Resolve(got.Event); err != nil || string(got.Event.Canonical) != want {
		t.Errorf("payload of %d bytes, %v", len(got.Event.Canonical), err)
	}
}

// Many delivery results are more than one record.
func TestDeliveriesSplit(t *testing.T) {
	r := newRig(t, nil)
	w := r.writer(t, kafkalog.WriterConfig{MaxEventBytes: 500})
	ds := make([]flow.Delivery, 100)
	for i := range ds {
		ds[i] = flow.Delivery{EventID: fmt.Sprint("event-", i)}
	}
	if err := w.AppendDeliveries(t.Context(), 2, ds); err != nil {
		t.Fatal(err)
	}
	rs, err := r.l.Ranges(t.Context())
	if err != nil || rs[2].Last < 2 {
		t.Fatalf("ranges %+v, %v", rs, err)
	}
	var got []flow.Delivery
	for _, rec := range r.read(t, 2, 0, int(rs[2].Last)) {
		got = append(got, rec.Event.Deliveries...)
	}
	if len(got) != len(ds) || got[0].EventID != "event-0" || got[99].EventID != "event-99" {
		t.Errorf("got %d deliveries", len(got))
	}
	if w.Stats.Events.Load() != 0 {
		t.Error("the results count as events")
	}
}

func TestBackpressureAndClose(t *testing.T) {
	r := newRig(t, nil)
	w := r.writer(t, kafkalog.WriterConfig{MaxPendingBytes: 10})
	err := w.Append(t.Context(), event("x"))
	if !errors.Is(err, archive.ErrBackpressure) || !errors.Is(err, ingest.ErrUnavailable) ||
		w.Stats.Backpressure.Load() != 1 || w.Stats.Pending.Load() != 0 {
		t.Errorf("over the limit: %v, %d", err, w.Stats.Backpressure.Load())
	}
	w.Close(t.Context())
	if err := w.Append(t.Context(), event("x")); !errors.Is(err, archive.ErrClosed) {
		t.Errorf("after Close: %v", err)
	}
}

// produce makes the broker answer the requests of the producers with fn.
func (r *rig) produce(fn func(*kmsg.ProduceRequest) (kmsg.Response, error, bool)) {
	r.brokers.ControlKey(int16(kmsg.Produce), func(q kmsg.Request) (kmsg.Response, error, bool) {
		r.brokers.KeepControl()
		req, _ := q.(*kmsg.ProduceRequest)
		return fn(req)
	})
}

// A broker that does not answer: the request ends as not committed, and the
// events without a key go to other partitions.
func TestStuckPartition(t *testing.T) {
	r := newRig(t, nil)
	w := r.writer(t, kafkalog.WriterConfig{})
	first := event("first")
	if err := w.Append(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	stuck := int32(first.Partition)
	r.produce(func(q *kmsg.ProduceRequest) (kmsg.Response, error, bool) {
		resp := q.ResponseKind().(*kmsg.ProduceResponse)
		for _, t := range q.Topics {
			rt := kmsg.NewProduceResponseTopic()
			rt.Topic, rt.TopicID = t.Topic, t.TopicID
			hit := false
			for _, p := range t.Partitions {
				rp := kmsg.NewProduceResponseTopicPartition()
				rp.Partition = p.Partition
				if p.Partition == stuck {
					rp.ErrorCode, hit = kerr.NotEnoughReplicas.Code, true
				}
				rt.Partitions = append(rt.Partitions, rp)
			}
			if !hit {
				return nil, nil, false //nolint:nilnil // not handled
			}
			resp.Topics = append(resp.Topics, rt)
		}
		return resp, nil, true
	})
	ctx, cancel := context.WithTimeout(t.Context(), 1200*time.Millisecond)
	defer cancel()
	ev := event("second")
	if err := w.Append(ctx, ev); !errors.Is(err, ingest.ErrUncommitted) || ev.Partition != first.Partition {
		t.Fatalf("append to the stuck partition %d: %v", ev.Partition, err)
	}
	next := event("third")
	if err := w.Append(t.Context(), next); err != nil || next.Partition == first.Partition {
		t.Errorf("append after the stuck one: partition %d, %v", next.Partition, err)
	}
}

// The broker commits a record but its answer is lost: the client sends it
// again, and the log has it once.
func TestLostAnswer(t *testing.T) {
	r := newRig(t, nil)
	w := r.writer(t, kafkalog.WriterConfig{})
	if err := w.Append(t.Context(), event("first")); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	r.produce(func(*kmsg.ProduceRequest) (kmsg.Response, error, bool) {
		if calls.Add(1) == 1 {
			return nil, errors.New("the connection closes"), true
		}
		return nil, nil, false //nolint:nilnil // not handled
	})
	ev := event("second")
	if err := w.Append(t.Context(), ev); err != nil {
		t.Fatal(err)
	}
	rs, err := r.l.Ranges(t.Context())
	if err != nil || rs[ev.Partition].Last != 2 || calls.Load() < 2 {
		t.Errorf("ranges %+v after %d calls, %v", rs, calls.Load(), err)
	}
}

// A record that is not an event does not stop the reads; an offset that the
// topic does not have does.
func TestBadRecordAndOffset(t *testing.T) {
	r := newRig(t, nil)
	cl, err := kgo.NewClient(kgo.SeedBrokers(r.brokers.ListenAddrs()...), kgo.RecordPartitioner(kgo.ManualPartitioner()))
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if err := cl.ProduceSync(t.Context(), &kgo.Record{Topic: kafkalogtest.Topic, Value: []byte("junk")}).FirstErr(); err != nil {
		t.Fatal(err)
	}
	if got := r.read(t, 0, 0, 1)[0]; got.Err == nil || got.Event != nil || got.Seq != 1 {
		t.Errorf("record %+v", got)
	}
	rd, err := r.l.NewReader()
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	rd.Start(0, 100)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		for _, b := range rd.Poll(ctx) {
			if b.Err != nil {
				return
			}
		}
	}
	t.Error("no error for an offset after the end")
}

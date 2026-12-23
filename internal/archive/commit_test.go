package archive

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
)

// The tests of the group commit: when a segment is sealed, and what an
// acknowledged event survives.

const call = 20 * time.Millisecond // the latency of one store call

// timed runs test with a fake clock on a folder whose calls take call: the
// times are exact.
func timed(t *testing.T, partitions int, cfg WriterConfig, test func(w *Writer)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		files, err := objstore.NewFile(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		a := open(t, files, partitions)
		st := &objstoretest.Faulty{Store: files, Delay: call}
		a.st = st
		w, err := a.NewWriter(ingA, cfg)
		if err != nil {
			t.Fatal(err)
		}
		test(w)
		w.Close(ctx)
		if w.keyed.Load() != 0 || w.Stats.Pending.Load() != 0 {
			t.Errorf("after the close: %d keyed segments, %d bytes pending", w.keyed.Load(), w.Stats.Pending.Load())
		}
	})
}

// took is the wait of one append.
func took(t *testing.T, w *Writer, ev *ingest.Event) time.Duration {
	t.Helper()
	start := time.Now()
	if err := w.Append(ctx, ev); err != nil {
		t.Error(err)
	}
	return time.Since(start)
}

func arrow(stream string) *ingest.Event {
	ev := event(0)
	ev.Arrow = &ingest.ArrowSource{StreamID: stream}
	return ev
}

// At low volume an event waits for the store only, not for more events. The
// next one waits until MaxSegmentAge after the last seal.
func TestQuietWriterCommitsAtOnce(t *testing.T) {
	timed(t, 4, WriterConfig{MaxSegmentAge: 100 * time.Millisecond}, func(w *Writer) {
		for _, ev := range []func() *ingest.Event{func() *ingest.Event { return event(1) }, func() *ingest.Event { return arrow("s") }} {
			for range 3 {
				if d := took(t, w, ev()); d != 2*call {
					t.Errorf("an event after a quiet time waited %s, want two calls", d)
				}
				if d := took(t, w, ev()); d != 100*time.Millisecond {
					t.Errorf("the event after it waited %s, want 100ms", d)
				}
				time.Sleep(time.Second)
			}
		}
	})
}

// Under load there is one segment for each MaxSegmentAge, and no event waits
// longer than that plus its commit.
func TestBusyWriterPace(t *testing.T) {
	timed(t, 8, WriterConfig{MaxSegmentAge: 50 * time.Millisecond}, func(w *Writer) {
		var wg sync.WaitGroup
		var mu sync.Mutex
		var worst time.Duration
		for i := range 2000 {
			wg.Go(func() {
				time.Sleep(time.Duration(i) * time.Millisecond)
				d := took(t, w, event(i))
				mu.Lock()
				worst = max(worst, d)
				mu.Unlock()
			})
		}
		wg.Wait()
		if n := w.Stats.Segments.Load(); n < 38 || n > 42 {
			t.Errorf("%d segments in 2 s, want about 40", n)
		}
		if d := worst; d > 50*time.Millisecond+2*call {
			t.Errorf("an event waited %s", d)
		}
	})
}

// Many partitions with a key share the pace: each one makes segments of its
// own, and the count of writes must not grow with the partitions.
func TestKeyedPartitionsSharePace(t *testing.T) {
	timed(t, 8, WriterConfig{MaxSegmentAge: 50 * time.Millisecond}, func(w *Writer) {
		var wg sync.WaitGroup
		parts := map[int]bool{}
		for s := range 64 {
			ev := arrow(fmt.Sprintf("stream-%d", s))
			parts[Partition(ingest.Key(ev), 8)] = true
			wg.Go(func() {
				for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
					if d := took(t, w, arrow(ev.Arrow.StreamID)); d > keyedShare*50*time.Millisecond+2*call {
						t.Errorf("waited %s", d)
					}
				}
			})
		}
		wg.Wait()
		// One segment for each 200 ms in each partition, and the start.
		if n, limit := int(w.Stats.Segments.Load()), len(parts)*13; n > limit {
			t.Errorf("%d segments of %d partitions in 2 s, want at most %d", n, len(parts), limit)
		}
	})
}

// Delivery results go with the next segment of their partition. Without one,
// they get a segment of their own after resultsAge.
func TestResultsWaitForEvents(t *testing.T) {
	results := []flow.Delivery{{EventID: "e", Signal: model.Traces}}
	timed(t, 1, WriterConfig{MaxSegmentAge: 50 * time.Millisecond}, func(w *Writer) {
		start := time.Now()
		if err := w.AppendDeliveries(ctx, 0, results); err != nil {
			t.Error(err)
		}
		if d := time.Since(start); d != resultsAge+2*call {
			t.Errorf("results alone waited %s", d)
		}
		time.Sleep(time.Second)
		done := make(chan error, 1)
		go func() { done <- w.AppendDeliveries(ctx, 0, results) }()
		time.Sleep(10 * time.Millisecond)
		if d := took(t, w, event(1)); d != 2*call {
			t.Errorf("the event waited %s with the results", d)
		}
		if err := <-done; err != nil {
			t.Error(err)
		}
		if n := w.Stats.Segments.Load(); n != 2 {
			t.Errorf("%d segments, want the results in the segment of the event", n)
		}
	})
}

// While the store is slow, the segments grow, and the sealed ones stay
// within the depth of each partition.
func TestSlowStoreGrowsSegments(t *testing.T) {
	timed(t, 2, WriterConfig{MaxSegmentAge: time.Millisecond}, func(w *Writer) {
		var wg sync.WaitGroup
		for i := range 1000 {
			wg.Go(func() {
				time.Sleep(time.Duration(i) * time.Millisecond)
				if err := w.Append(ctx, event(i)); err != nil {
					t.Error(err)
				}
				for _, wp := range w.parts {
					if n := wp.inflight.Load(); n > pipelineDepth {
						t.Errorf("%d segments in flight in one partition", n)
					}
				}
			})
		}
		wg.Wait()
		// A partition commits at most one segment for each call.
		if n := w.Stats.Segments.Load(); n > 2*1000/20+10 {
			t.Errorf("%d segments in 1 s of 20 ms calls", n)
		}
	})
}

// Full segments go round the partitions too: the partitions then compress and
// commit at the same time, and a burst does not fill the queue of one.
func TestFullSegmentsGoRound(t *testing.T) {
	timed(t, 8, WriterConfig{MaxSegmentAge: time.Second, MaxSegmentBytes: 4096, MaxEventBytes: 4096}, func(w *Writer) {
		var wg sync.WaitGroup
		var mu sync.Mutex
		parts := map[int]int{}
		for i := range 90 { // three in each segment
			wg.Go(func() {
				ev := event(i)
				ev.Canonical = bytes.Repeat([]byte("x"), 1000)
				if err := w.Append(ctx, ev); err != nil {
					t.Errorf("a burst that the partitions can take: %v", err)
				}
				mu.Lock()
				defer mu.Unlock()
				parts[ev.Partition]++
			})
		}
		wg.Wait()
		if n := w.Stats.Segments.Load(); len(parts) != 8 || n < 30 || n > 32 {
			t.Errorf("%d segments, events by partition %v", w.Stats.Segments.Load(), parts)
		}
	})
}

// acked appends events from many clients until stop closes, and gives the
// ids that got an answer without an error.
func acked(w *Writer, clients int, limit time.Duration, next func() *ingest.Event, stop <-chan struct{}) func() []string {
	var mu sync.Mutex
	var ids []string
	var wg sync.WaitGroup
	for range clients {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				ev := next()
				tctx, cancel := context.WithTimeout(ctx, limit)
				err := w.Append(tctx, ev)
				cancel()
				if err == nil {
					mu.Lock()
					ids = append(ids, ev.ID)
					mu.Unlock()
				} else {
					time.Sleep(time.Millisecond)
				}
			}
		})
	}
	return func() []string { wg.Wait(); return ids }
}

// checkAcked fails when an acknowledged event is not readable. readAll fails
// when an event is there two times.
func checkAcked(t *testing.T, a *Archive, ids []string) {
	t.Helper()
	got := readAll(t, a)
	for _, id := range ids {
		ev := got[id]
		if ev == nil {
			t.Fatalf("the acknowledged event %s is lost (%d of %d events are there)", id, len(got), len(ids))
		}
		if err := a.Resolve(ev); err != nil {
			t.Fatalf("event %s: %v", id, err)
		}
	}
	t.Logf("%d acknowledged, %d stored", len(ids), len(got))
}

// Calls fail, answers get lost and the store goes away while segments are
// sealed. Clients give up while a commit runs, and some events have large
// payloads. Then the ingestor stops with open segments. Each acknowledged
// event is there one time.
func TestAcknowledgedSurvivesFaults(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 4)
		var down atomic.Bool
		st.SetDelay(2 * time.Millisecond)
		st.SetFail(func(string, string) error {
			if down.Load() || rand.IntN(10) == 0 {
				return objstoretest.ErrInjected
			}
			return nil
		})
		st.SetLose(func(string, string) error {
			if rand.IntN(20) == 0 {
				return objstoretest.ErrInjected
			}
			return nil
		})
		cfg := WriterConfig{MaxSegmentAge: 2 * time.Millisecond, RetryMax: 20 * time.Millisecond, MaxEventBytes: 2048, MaxPendingBytes: 64 << 10}
		w, err := a.NewWriter(ingA, cfg)
		if err != nil {
			t.Fatal(err)
		}
		stop := make(chan struct{})
		wait := acked(w, 40, 60*time.Millisecond, func() *ingest.Event {
			ev := event(rand.Int())
			switch rand.IntN(8) {
			case 0:
				ev.Canonical = bytes.Repeat([]byte("large"), 1000)
				ev.Raw = &ingest.Raw{Data: ev.Canonical}
			case 1:
				ev.Arrow = &ingest.ArrowSource{StreamID: "s"}
			default:
			}
			return ev
		}, stop)
		// A pending limit that one large event fits in: the queue is bounded.
		for range 6 {
			time.Sleep(100 * time.Millisecond)
			down.Store(!down.Load())
			if p := w.Stats.Pending.Load(); p > int64(cfg.MaxPendingBytes) {
				t.Errorf("%d bytes pending", p)
			}
		}
		down.Store(false)
		w.Close(ctx) // the clients still send
		close(stop)
		ids := wait()
		st.SetFail(nil)
		st.SetLose(nil)
		if len(ids) == 0 {
			t.Fatal("no event was acknowledged")
		}
		checkAcked(t, a, ids)
	})
}

// The store is away for the full stop of the ingestor: the clients of the
// open and of the sealed segments get an error, never an answer without a
// commit, and the stop ends.
func TestCloseWithoutStore(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 2)
		st.SetFail(func(string, string) error { return objstoretest.ErrInjected })
		w, err := a.NewWriter(ingA, fastCfg)
		if err != nil {
			t.Fatal(err)
		}
		errs := make(chan error, 60)
		for i := range 60 {
			go func() { errs <- w.Append(ctx, event(i)) }()
			time.Sleep(200 * time.Microsecond)
		}
		tctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		w.Close(tctx)
		for range 60 {
			if err := <-errs; !errors.Is(err, ingest.ErrUnavailable) {
				t.Fatalf("append: %v", err)
			}
		}
		if n := w.Stats.Pending.Load(); n != 0 {
			t.Errorf("%d bytes pending after the stop", n)
		}
		st.SetFail(nil)
		if got := readAll(t, a); len(got) != 0 {
			t.Errorf("%d events are visible", len(got))
		}
	})
}

// A client that goes away during the commit gets a retryable error that
// tells that the event can still come, and the others get their answer.
func TestClientLeavesDuringCommit(t *testing.T) {
	timed(t, 1, WriterConfig{MaxSegmentAge: 50 * time.Millisecond}, func(w *Writer) {
		tctx, cancel := context.WithTimeout(ctx, call+call/2) // in the manifest write
		defer cancel()
		left := event(1)
		both := make(chan error, 1)
		go func() { both <- w.Append(ctx, event(2)) }()
		if err := w.Append(tctx, left); !errors.Is(err, ingest.ErrUncommitted) || !errors.Is(err, ingest.ErrUnavailable) {
			t.Errorf("append: %v", err)
		}
		if err := <-both; err != nil {
			t.Error(err)
		}
		if got := readAll(t, w.a); got[left.ID] == nil {
			t.Errorf("the event of the client that left is not there: %d events", len(got))
		}
	})
}

// BenchmarkCommit measures the writer with the latency of S3 and without its
// server: the CPU is the one of the writer. The clients send events of the
// size of 5, 500 and 5,000 spans as fast as they get their answers.
func BenchmarkCommit(b *testing.B) {
	for _, size := range []int{1 << 10, 100 << 10, 2560 << 10} {
		for _, partitions := range []int{1, 4, 16} {
			b.Run(fmt.Sprintf("size=%dKiB/partitions=%d", size>>10, partitions), func(b *testing.B) {
				a, err := Open(ctx, &latent{delay: 30 * time.Millisecond}, "default", partitions)
				if err != nil {
					b.Fatal(err)
				}
				w, err := a.NewWriter(ingA, WriterConfig{MaxPendingBytes: 512 << 20})
				if err != nil {
					b.Fatal(err)
				}
				payload := make([]byte, size)
				for i := range payload { // some repetition, as in telemetry
					payload[i] = byte('a' + (i/7*i/64)%23)
				}
				b.SetParallelism(max(4, min(512, 24<<20/size)))
				b.SetBytes(int64(size))
				b.ReportAllocs()
				b.ResetTimer()
				b.RunParallel(func(pb *testing.PB) {
					for pb.Next() {
						ev := &ingest.Event{Signal: model.Traces, Canonical: payload, Raw: &ingest.Raw{Data: payload}}
						for w.Append(ctx, ev) != nil { // refused: as a client that sends it again
							time.Sleep(10 * time.Millisecond)
							ev = &ingest.Event{Signal: model.Traces, Canonical: payload, Raw: &ingest.Raw{Data: payload}}
						}
					}
				})
				b.StopTimer()
				w.Close(ctx)
				b.ReportMetric(float64(w.Stats.Events.Load())/float64(max(w.Stats.Segments.Load(), 1)), "events/segment")
				b.ReportMetric(float64(w.Stats.Backpressure.Load())/float64(b.N), "refused/op")
			})
		}
	}
}

// latent is a store that takes its time and forgets the data.
type latent struct {
	objstore.Store
	delay time.Duration
}

func (*latent) Delete(context.Context, string) error { return nil }

func (l *latent) Create(_ context.Context, key string, data []byte) (objstore.Object, error) {
	time.Sleep(l.delay)
	return objstore.Object{Key: key, Size: int64(len(data))}, nil
}

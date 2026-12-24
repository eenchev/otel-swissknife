package kafkalog

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/ingest"
)

const (
	// linger is how long a record waits for more records of its batch.
	linger = 5 * time.Millisecond
	// spread is how many bytes of events without a key go to one partition
	// before the next partition gets them.
	spread = 256 << 10
	// stuckAfter is how long a partition can have records without an answer
	// before the events without a key avoid it: its broker can be down.
	stuckAfter = time.Second
	// deliveryTimeout is how long the client tries to write a record. The
	// request of the record ended before with ingest.timeout.
	deliveryTimeout = 30 * time.Second
	// maxRecords is the most records that wait: ingest.max_pending limits
	// their bytes.
	maxRecords = 1 << 20
)

// Writer writes the events of one ingestor boot to the topic. Append returns
// only after all in-sync replicas have the record (acks=all). The client is
// idempotent: a repeat after a lost answer makes no second record.
type Writer struct {
	l   *Log
	ar  *archive.Archive
	id  archive.Stream
	cl  *kgo.Client
	cfg WriterConfig
	// parts is what waits in each partition; written chooses the partition
	// of the events without a key.
	parts   []partState
	written atomic.Uint64
	closed  atomic.Bool
	Stats   archive.WriterStats
}

// WriterConfig sets the limits of a writer.
type WriterConfig struct {
	// MaxPendingBytes limits the bytes that wait for their commit; over it,
	// Append returns archive.ErrBackpressure at once.
	MaxPendingBytes int
	// MaxEventBytes is the largest record. The limit of the topic applies
	// too. The payloads of a larger event go to the payload store of the
	// archive.
	MaxEventBytes int
}

// partState is what waits in one partition.
type partState struct {
	waiting atomic.Int64
	// moved is when the last record got its answer, or the first one began
	// to wait.
	moved atomic.Int64
}

// NewWriter starts the writer of the ingestor boot id. The archive keeps the
// payloads of the large events.
func (l *Log) NewWriter(ar *archive.Archive, id archive.Instance, cfg WriterConfig) (*Writer, error) {
	comp := kgo.ZstdCompression()
	if l.cipher != nil {
		comp = kgo.NoCompression()
		cfg.MaxEventBytes -= l.cipher.Overhead()
	}
	cfg.MaxEventBytes = min(cfg.MaxEventBytes, l.batch-batchRoom)
	w := &Writer{
		l: l, ar: ar, id: archive.Stream{Ingestor: id.ID, Boot: id.Boot}, cfg: cfg,
		parts: make([]partState, l.partitions),
	}
	// The ingestors do not go round the partitions in step.
	w.written.Store(uint64(archive.Partition([]byte(id.ID+id.Boot), l.partitions)) * spread) //nolint:gosec // small
	cl, err := kgo.NewClient(append(l.opts[:len(l.opts):len(l.opts)],
		kgo.DefaultProduceTopic(l.topic), kgo.RecordPartitioner(kgo.ManualPartitioner()),
		kgo.RequiredAcks(kgo.AllISRAcks()), kgo.ProducerBatchCompression(comp, kgo.NoCompression()),
		kgo.ProducerBatchMaxBytes(int32(l.batch)), //nolint:gosec // at most maxBatch
		kgo.ProducerLinger(linger), kgo.RecordDeliveryTimeout(deliveryTimeout), kgo.MaxBufferedRecords(maxRecords),
	)...)
	if err != nil {
		return nil, fmt.Errorf("kafka_log: %w", err)
	}
	w.cl = cl
	return w, nil
}

// WriterStats are the counters of the writer.
func (w *Writer) WriterStats() *archive.WriterStats { return &w.Stats }

// Append writes the event and waits until Kafka committed it, or ctx ends.
// After an error the event can still be committed later: the client sends it
// again, and the duplicate has a new id.
func (w *Writer) Append(ctx context.Context, ev *ingest.Event) error {
	val, undo, err := w.ar.EncodeEvent(ev, w.id, w.cfg.MaxEventBytes)
	if err != nil {
		return err
	}
	if key := ingest.Key(ev); key != nil {
		ev.Partition = archive.Partition(key, len(w.parts))
	} else {
		ev.Partition = w.next(len(val), time.Now())
	}
	done, err := w.produce(ctx, ev, val)
	if err != nil {
		undo(ctx) // the log does not have the event
		return err
	}
	if ev.Queued != nil {
		ev.Queued()
	}
	return wait(ctx, done)
}

// AppendDeliveries writes the delivery results of earlier events of the
// partition, and waits until they are committed.
func (w *Writer) AppendDeliveries(ctx context.Context, partition int, ds []flow.Delivery) error {
	ev := w.ar.ResultsEvent(w.id, ds)
	ev.Partition = partition
	val := ev.Marshal()
	if len(val) > w.cfg.MaxEventBytes && len(ds) > 1 {
		return errors.Join(w.AppendDeliveries(ctx, partition, ds[:len(ds)/2]),
			w.AppendDeliveries(ctx, partition, ds[len(ds)/2:]))
	}
	done, err := w.produce(ctx, ev, val)
	if err != nil {
		return err
	}
	return wait(ctx, done)
}

func wait(ctx context.Context, done <-chan error) error {
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return fmt.Errorf("%w: %w", ingest.ErrUncommitted, ctx.Err())
	}
}

// next is the partition of an event of size bytes without a key. It avoids
// the partitions that do not answer.
func (w *Writer) next(size int, now time.Time) int {
	from := int(w.written.Add(uint64(size)) / spread % uint64(len(w.parts))) //nolint:gosec // a partition
	for i := range w.parts {
		if p := (from + i) % len(w.parts); !w.parts[p].stuck(now) {
			return p
		}
	}
	return from
}

func (s *partState) stuck(now time.Time) bool {
	return s.waiting.Load() > 0 && now.UnixNano()-s.moved.Load() > int64(stuckAfter)
}

// produce hands the record to the client. done gets the result.
func (w *Writer) produce(ctx context.Context, ev *ingest.Event, val []byte) (done <-chan error, err error) {
	if w.closed.Load() {
		return nil, fmt.Errorf("%w: %w", ingest.ErrUnavailable, archive.ErrClosed)
	}
	data, err := w.l.seal(val)
	if err != nil {
		return nil, err
	}
	size := int64(len(data))
	if w.Stats.Pending.Add(size) > int64(w.cfg.MaxPendingBytes) {
		w.Stats.Pending.Add(-size)
		w.Stats.Backpressure.Add(1)
		return nil, fmt.Errorf("%w: %w", ingest.ErrUnavailable, archive.ErrBackpressure)
	}
	start := time.Now()
	part := &w.parts[ev.Partition]
	if part.waiting.Add(1) == 1 {
		part.moved.Store(start.UnixNano())
	}
	res := make(chan error, 1)
	// The record does not end with the context of the request: when the
	// client goes away, the event can be in the log already. Its time is
	// now, not that of the event: deliveryTimeout counts from it.
	w.cl.TryProduce(context.WithoutCancel(ctx), &kgo.Record{
		Topic: w.l.topic, Partition: int32(ev.Partition), Value: data, //nolint:gosec // at most 1024
	}, func(_ *kgo.Record, err error) {
		now := time.Now()
		w.Stats.Pending.Add(-size)
		part.waiting.Add(-1)
		if err == nil {
			part.moved.Store(now.UnixNano())
			if len(ev.Deliveries) == 0 {
				w.Stats.Events.Add(1)
				w.Stats.Stages.Observe(now.Sub(start), archive.StageKafka)
			}
			w.Stats.RawBytes.Add(uint64(len(val)))
		} else {
			w.Stats.Failed.Add(1)
		}
		res <- failure(err)
	})
	return res, nil
}

// failure tells the client whether a retry can help.
func failure(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, kerr.MessageTooLarge), errors.Is(err, kerr.RecordListTooLarge):
		return fmt.Errorf("%w: %w", ingest.ErrTooLarge, err)
	case errors.Is(err, kgo.ErrMaxBuffered):
		return fmt.Errorf("%w: %w", ingest.ErrUnavailable, archive.ErrBackpressure)
	}
	return fmt.Errorf("%w: kafka: %w", ingest.ErrUnavailable, err)
}

// Progress is empty: Main reads the backlog of the log from Kafka.
func (*Writer) Progress(context.Context) ([]archive.Progress, error) {
	return []archive.Progress{}, nil
}

// Close waits until the records are committed, or ctx ends; then the waiting
// appends fail.
func (w *Writer) Close(ctx context.Context) {
	w.closed.Store(true)
	_ = w.cl.Flush(ctx)
	w.cl.Close()
}

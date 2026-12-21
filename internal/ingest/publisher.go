package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/kafkaotlp"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

var (
	// ErrUnavailable means the event did not cross the durable boundary:
	// the client can send the request again.
	ErrUnavailable = errors.New("durable ingestion unavailable")
	// ErrTooLarge means the event is larger than ingest.max_event_size,
	// also without its raw payload: a retry cannot help.
	ErrTooLarge = errors.New("ingress event too large")
)

// Publisher sends an event to the durable stream. Publish returns when
// the broker acknowledged the event (as ingest.acks sets), or with an
// error.
type Publisher interface {
	Publish(ctx context.Context, ev *Event) error
	Close()
}

// Boundary is the one ingestion boundary of all receivers. A nil Boundary
// (the standalone and worker roles) does nothing.
type Boundary struct {
	id  storage.Identity
	pub Publisher
	raw bool
}

// NewBoundary makes the boundary of an ingestor: it gives each event the
// identity id and publishes it with pub. raw false leaves out the
// original payloads.
func NewBoundary(id storage.Identity, pub Publisher, raw bool) *Boundary {
	return &Boundary{id: id, pub: pub, raw: raw}
}

// Active tells whether events cross the boundary. When it is false, the
// adapters need not make events.
func (b *Boundary) Active() bool { return b != nil }

// KeepsRaw tells whether the events keep the original payloads.
func (b *Boundary) KeepsRaw() bool { return b != nil && b.raw }

// Admit completes the event (version, ids, time) and publishes it. The
// request is accepted only after Admit returns nil.
func (b *Boundary) Admit(ctx context.Context, ev *Event) error {
	ev.Version = Version
	ev.Tenant, ev.Ingestor, ev.Boot = b.id.Tenant, b.id.Ingestor, b.id.Boot
	if ev.Received.IsZero() {
		ev.Received = time.Now()
	}
	if ev.ID == "" {
		ev.ID = NewID(ev.Received)
	}
	if ev.RequestID == "" {
		ev.RequestID = ev.ID
	}
	if !b.raw && ev.Raw != nil {
		ev.Raw, ev.RawOmitted = nil, "disabled"
	}
	return b.pub.Publish(ctx, ev)
}

// Close stops the publisher.
func (b *Boundary) Close() {
	if b != nil {
		b.pub.Close()
	}
}

// KafkaPublisher publishes to the internal Kafka topics.
type KafkaPublisher struct {
	c        *kgo.Client
	cfg      config.Ingest
	timeout  time.Duration
	max      int
	payloads Payloads
	// quit stops the topic check.
	quit chan struct{}
}

// batchSlack is the room for the record key, headers and batch header
// over the largest event.
const batchSlack = 64 << 10

// NewKafkaPublisher connects to the internal Kafka of cfg (validated).
// payloads keeps the payloads of events over the size limit; nil: such
// requests are refused.
func NewKafkaPublisher(cfg config.Ingest, payloads Payloads) (*KafkaPublisher, error) {
	opts, err := kafkaotlp.Options(cfg.Kafka)
	if err != nil {
		return nil, err
	}
	maxBytes := int(cfg.MaxEventSize)
	opts = append(opts,
		kgo.ProducerBatchMaxBytes(int32(min(maxBytes+batchSlack, 1<<30))), //nolint:gosec // capped
		kgo.ProducerBatchCompression(kgo.Lz4Compression(), kgo.NoCompression()),
		kgo.ProducerLinger(0),
		kgo.RecordDeliveryTimeout(cfg.Timeout.D()),
	)
	if cfg.Acks == "leader" {
		// Idempotent writes need all acks.
		opts = append(opts, kgo.RequiredAcks(kgo.LeaderAck()), kgo.DisableIdempotentWrite())
	} else {
		opts = append(opts, kgo.RequiredAcks(kgo.AllISRAcks()))
	}
	c, err := kgo.NewClient(opts...)
	if err != nil {
		return nil, err
	}
	p := &KafkaPublisher{
		c: c, cfg: cfg, timeout: cfg.Timeout.D(), max: maxBytes, payloads: payloads, quit: make(chan struct{}),
	}
	go p.warnWeakTopics()
	return p, nil
}

// Key is the partition key of an event. The batches of one Arrow stream
// and the records of one source partition keep their order; all other
// events spread over the partitions. No key keeps the spans of one trace
// together.
func Key(ev *Event) []byte {
	switch {
	case ev.Arrow != nil:
		return []byte(ev.Arrow.StreamID)
	case ev.Kafka != nil:
		return []byte(ev.Kafka.Topic + "/" + strconv.Itoa(int(ev.Kafka.Partition)))
	}
	return []byte(ev.ID)
}

// Payloads keeps the payloads that are too large for an event
// (storage.Archive).
type Payloads interface {
	Put(key string, data []byte) error
	Get(key string, maxBytes int64) ([]byte, error)
}

// Encode marshals the event within maxBytes. When it is too large, the
// raw payload and then the canonical payload go to the payload store, and
// the event keeps a reference. Without a store, or when even the
// references do not fit, ErrTooLarge: the request is refused, never
// dropped in silence.
func Encode(ev *Event, maxBytes int, store Payloads, storeType string) ([]byte, error) {
	val := ev.Marshal()
	if len(val) <= maxBytes {
		return val, nil
	}
	if store == nil {
		Stats.TooLarge.Add(1)
		return nil, fmt.Errorf("%w: %d bytes, the limit is %d and there is no payload store", ErrTooLarge, len(val), maxBytes)
	}
	if ev.Raw != nil && len(ev.Raw.Data) > 0 {
		ref, err := offload(store, storeType, ev, "raw", ev.Raw.Data)
		if err != nil {
			return nil, err
		}
		ev.RawRef, ev.Raw.Data = ref, nil
		if val = ev.Marshal(); len(val) <= maxBytes {
			return val, nil
		}
	}
	ref, err := offload(store, storeType, ev, "otlp", ev.Canonical)
	if err != nil {
		return nil, err
	}
	ev.CanonicalRef, ev.Canonical = ref, nil
	if val = ev.Marshal(); len(val) > maxBytes {
		Stats.TooLarge.Add(1)
		return nil, fmt.Errorf("%w: %d bytes without its payloads, the limit is %d", ErrTooLarge, len(val), maxBytes)
	}
	return val, nil
}

// offload writes one payload to the store before the event is published:
// the event never points to a payload that is not stored.
func offload(store Payloads, storeType string, ev *Event, kind string, data []byte) (*Ref, error) {
	t := ev.Received.UTC()
	key := fmt.Sprintf("payloads/v1/%s/%04d/%02d/%02d/%s.%s", ev.Signal, t.Year(), t.Month(), t.Day(), ev.ID, kind)
	if err := store.Put(key, data); err != nil {
		return nil, fmt.Errorf("%w: payload store: %w", ErrUnavailable, err)
	}
	Stats.Offloaded.Add(1)
	sum := sha256.Sum256(data)
	return &Ref{Store: storeType, Key: key, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}, nil
}

// Resolve reads the canonical payload of ev from the store when the event
// has only a reference, and checks its sha256. The raw payload stays in
// the store: the pipeline does not need it.
func Resolve(ev *Event, store Payloads) error {
	ref := ev.CanonicalRef
	if ref == nil {
		return nil
	}
	if store == nil {
		return fmt.Errorf("event %s: payload %s: no payload store", ev.ID, ref.Key)
	}
	b, err := store.Get(ref.Key, ref.Size)
	if err != nil {
		return fmt.Errorf("event %s: payload %s: %w", ev.ID, ref.Key, err)
	}
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != ref.SHA256 {
		return fmt.Errorf("event %s: payload %s: the sha256 does not match", ev.ID, ref.Key)
	}
	ev.Canonical = b
	return nil
}

// Publish sends the event and waits for the acknowledgement, at most
// ingest.timeout. A cancelled ctx (the client went away) ends the wait
// too; the event can still arrive in the topic then.
func (p *KafkaPublisher) Publish(ctx context.Context, ev *Event) error {
	var storeType string
	if ps := p.cfg.PayloadStore; ps != nil {
		storeType = ps.Type
	}
	val, err := Encode(ev, p.max, p.payloads, storeType)
	if err != nil {
		Stats.failed(ev, err)
		return err
	}
	rec := &kgo.Record{
		Topic: p.cfg.Topic(ev.Signal), Key: Key(ev), Value: val,
		Headers: []kgo.RecordHeader{
			{Key: "osk-event-version", Value: []byte(strconv.Itoa(Version))},
			{Key: "osk-event-id", Value: []byte(ev.ID)},
			{Key: "osk-ingestor-id", Value: []byte(ev.Ingestor)},
		},
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	start := time.Now()
	// Wait for the acknowledgement or the timeout, whichever is first. A
	// record that is still in flight at the timeout can arrive later:
	// the client is told to retry, and the retry is a duplicate.
	done := make(chan error, 1)
	p.c.Produce(ctx, rec, func(_ *kgo.Record, err error) { done <- err })
	select {
	case err = <-done:
	case <-ctx.Done():
		err = ctx.Err()
	}
	Stats.PublishNanos.Add(uint64(time.Since(start).Nanoseconds())) //nolint:gosec // a duration
	if err != nil {
		err = fmt.Errorf("%w: %w", ErrUnavailable, err)
		Stats.failed(ev, err)
		return err
	}
	Stats.published(ev, len(val))
	return nil
}

// closeWait is the longest wait for the events in flight at Close.
const closeWait = 5 * time.Second

// Close waits a short time for the events in flight, then stops the
// client. The receivers stop first, thus no new events arrive.
func (p *KafkaPublisher) Close() {
	close(p.quit)
	ctx, cancel := context.WithTimeout(context.Background(), closeWait)
	defer cancel()
	_ = p.c.Flush(ctx) // at the timeout, the waiting clients get a retryable error
	p.c.Close()
}

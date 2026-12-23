package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"time"
)

var (
	// ErrUnavailable means the event did not cross the durable boundary:
	// the client can send the request again.
	ErrUnavailable = errors.New("durable ingestion unavailable")
	// ErrTooLarge means the event is larger than the limit, also without
	// its payloads: a retry cannot help.
	ErrTooLarge = errors.New("ingress event too large")
	// ErrUncommitted is an ErrUnavailable for an event that the writer
	// has: the caller stopped to wait, but the commit can still come.
	ErrUncommitted = fmt.Errorf("%w: the commit did not come in time", ErrUnavailable)
)

// Appender writes an event durably (archive.Writer). Append returns nil
// only after the event is committed.
type Appender interface {
	Append(ctx context.Context, ev *Event) error
}

// Boundary is the one ingestion boundary of all receivers. A nil Boundary
// (the standalone role) does nothing.
type Boundary struct {
	app     Appender
	raw     bool
	timeout time.Duration
	results *Deliveries
}

// NewBoundary makes the boundary of an ingestor: it writes each event
// with app and waits at most timeout. raw false leaves out the original
// payloads.
func NewBoundary(app Appender, raw bool, timeout time.Duration) *Boundary {
	return &Boundary{app: app, raw: raw, timeout: timeout}
}

// SetDeliveries tells the analyzers through d that a request was refused
// although its event can still be committed. Call it before the first Admit.
func (b *Boundary) SetDeliveries(d *Deliveries) { b.results = d }

// Active tells whether events cross the boundary. When it is false, the
// adapters need not make events.
func (b *Boundary) Active() bool { return b != nil }

// KeepsRaw tells whether the events keep the original payloads.
func (b *Boundary) KeepsRaw() bool { return b != nil && b.raw }

// Admit completes the event (ids, time) and writes it. The request is
// accepted only after Admit returns nil: then the event is committed in
// the shared storage.
func (b *Boundary) Admit(ctx context.Context, ev *Event) error {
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
	ctx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	start := time.Now()
	err := b.app.Append(ctx, ev)
	Stats.WaitNanos.Add(uint64(time.Since(start).Nanoseconds())) //nolint:gosec // a duration
	if err != nil {
		if !errors.Is(err, ErrTooLarge) && !errors.Is(err, ErrUnavailable) {
			err = fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		// The client sends the request again, as a new event. A Kafka record
		// keeps its id: the next try has the results.
		if b.results != nil && ev.Kafka == nil && errors.Is(err, ErrUncommitted) {
			b.results.refused(ev)
		}
		Stats.failed(ev, err)
		return err
	}
	Stats.accepted(ev)
	return nil
}

// Key is the partition key of an event. The batches of one Arrow stream
// and the records of one source partition keep their order. It is nil for
// all other events: they can go to any partition.
func Key(ev *Event) []byte {
	switch {
	case ev.Arrow != nil:
		return []byte(ev.Arrow.StreamID)
	case ev.Kafka != nil:
		return []byte(ev.Kafka.Topic + "/" + strconv.Itoa(int(ev.Kafka.Partition)))
	}
	return nil
}

// Payloads keeps the payloads that are too large for an event.
type Payloads interface {
	Put(key string, data []byte) error
	Get(key string, maxBytes int64) ([]byte, error)
}

// Encode marshals the event within maxBytes. When it is too large, the
// raw payload and then the canonical payload go to the payload store, and
// the event keeps a reference. When both are the same bytes, they are one
// payload. Without a store, or when even the references do not fit,
// ErrTooLarge: the request is refused, never dropped in silence.
func Encode(ev *Event, maxBytes int, store Payloads, storeType string) ([]byte, error) {
	var val []byte
	if len(ev.Canonical) <= maxBytes { // else its copy is for nothing
		if val = ev.Marshal(); len(val) <= maxBytes {
			return val, nil
		}
	}
	if store == nil {
		Stats.TooLarge.Add(1)
		return nil, fmt.Errorf("%w: the limit is %d bytes and there is no payload store", ErrTooLarge, maxBytes)
	}
	same := ev.rawIsCanonical()
	if ev.Raw != nil && len(ev.Raw.Data) > 0 && !same {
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
	if same {
		ev.RawRef, ev.Raw.Data = ref, nil
	}
	if val = ev.Marshal(); len(val) > maxBytes {
		Stats.TooLarge.Add(1)
		return nil, fmt.Errorf("%w: %d bytes without its payloads, the limit is %d", ErrTooLarge, len(val), maxBytes)
	}
	return val, nil
}

// offload writes one payload to the store before the event is written:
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

// ErrPayload means that a stored payload is not the one of its event: a
// retry reads the same bytes.
var ErrPayload = errors.New("the sha256 does not match")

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
		return fmt.Errorf("event %s: payload %s: %w", ev.ID, ref.Key, ErrPayload)
	}
	ev.Canonical = b
	return nil
}

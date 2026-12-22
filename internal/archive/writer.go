package archive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/objstore"
)

var (
	// ErrBackpressure means the writer has too many bytes that wait for
	// their commit: the client must try again later.
	ErrBackpressure = errors.New("archive: too many pending bytes")
	// ErrClosed means the writer is closed.
	ErrClosed = errors.New("archive: writer closed")
)

// WriterConfig sets the batching and the limits of a writer.
type WriterConfig struct {
	// A segment is sealed when it reaches MaxSegmentBytes or
	// MaxSegmentEvents, or when its first event is MaxSegmentAge old.
	// While the queue of a partition is full, an open segment can get
	// more than MaxSegmentEvents events, but never more bytes.
	MaxSegmentBytes  int
	MaxSegmentEvents int
	MaxSegmentAge    time.Duration
	// MaxPendingBytes limits the bytes that wait for their commit; over
	// it, Append returns ErrBackpressure at once.
	MaxPendingBytes int
	// MaxEventBytes is the largest event in a segment; the payloads of a
	// larger event go to the payload store, and the event keeps a
	// reference.
	MaxEventBytes int
	// RetryMax is the longest wait between two attempts of a commit.
	RetryMax time.Duration
}

func (c *WriterConfig) defaults() {
	or := func(v *int, d int) {
		if *v <= 0 {
			*v = d
		}
	}
	or(&c.MaxSegmentBytes, 8<<20)
	or(&c.MaxSegmentEvents, 10000)
	or(&c.MaxPendingBytes, 64<<20)
	or(&c.MaxEventBytes, 4<<20)
	c.MaxEventBytes = min(c.MaxEventBytes, c.MaxSegmentBytes)
	if c.MaxSegmentAge <= 0 {
		c.MaxSegmentAge = 200 * time.Millisecond
	}
	if c.RetryMax <= 0 {
		c.RetryMax = 5 * time.Second
	}
}

// WriterStats are the counters of a writer.
type WriterStats struct {
	Events       atomic.Uint64
	Segments     atomic.Uint64
	Bytes        atomic.Uint64 // the stored size
	RawBytes     atomic.Uint64 // the size before compression
	Retries      atomic.Uint64
	Backpressure atomic.Uint64
	Failed       atomic.Uint64
	Pending      atomic.Int64
}

// Writer writes the events of one ingestor boot. Append returns only
// after the segment of the event is committed: its manifest is written.
// The segments of one partition are committed in order, without gaps:
// the writer does not start the next segment of a partition before the
// last one is committed.
type Writer struct {
	a     *Archive
	id    Stream
	cfg   WriterConfig
	parts []*wpart
	quit  chan struct{}
	// stop ends the ager; agerDone tells it ended.
	stop     chan struct{}
	agerDone chan struct{}
	wg       sync.WaitGroup
	Stats    WriterStats

	// free is the partition of the events without a key, and freeBatch its
	// segment: they move to the next partition with each segment.
	freeMu    sync.Mutex
	free      int
	freeBatch *batch
}

type wpart struct {
	p      int
	mu     sync.Mutex
	cur    *batch
	seq    uint64
	closed bool
	ch     chan *batch
	// inflight counts the sealed segments that are not committed yet.
	inflight atomic.Int32
	// tail is the backlog of the partition (Progress).
	tail tail
}

// batch is one segment in progress.
type batch struct {
	seq    uint64
	events [][]byte
	bytes  int
	// offloaded counts the events with payloads in the payload store.
	offloaded int
	opened    time.Time
	first     time.Time
	last      time.Time
	sigs      map[string]int
	done      chan struct{}
	err       error
}

// sealedQueue is how many sealed segments of one partition can wait for
// their commit.
const sealedQueue = 4

// pipelineDepth is how many segments of one partition the age limit
// seals while earlier ones are not committed yet.
const pipelineDepth = 2

// NewWriter starts the writer of the ingestor boot id.
func (a *Archive) NewWriter(id Instance, cfg WriterConfig) (*Writer, error) {
	if err := id.check("ingestor"); err != nil {
		return nil, err
	}
	cfg.defaults()
	w := &Writer{
		a: a, id: Stream{Ingestor: id.ID, Boot: id.Boot}, cfg: cfg, quit: make(chan struct{}),
		stop: make(chan struct{}), agerDone: make(chan struct{}),
		free: Partition([]byte(id.ID+id.Boot), a.Partitions()), // the ingestors do not go round in step
	}
	for p := range a.Partitions() {
		wp := &wpart{p: p, ch: make(chan *batch, sealedQueue)}
		w.parts = append(w.parts, wp)
		w.wg.Go(func() { w.flusher(wp) })
	}
	go w.ager()
	return w, nil
}

// Partition is the partition of a key: the batches of one Arrow stream
// and the records of one source Kafka partition stay in one partition, in
// order.
func Partition(key []byte, partitions int) int {
	h := fnv.New32a()
	_, _ = h.Write(key)
	return int(h.Sum32() % uint32(partitions)) //nolint:gosec // partitions is at most 1024
}

// Append adds the event to a segment and waits until the segment is
// committed or ctx ends. After an error the event can still be committed
// later: the client sends it again, and the duplicate has a new id.
func (w *Writer) Append(ctx context.Context, ev *ingest.Event) error {
	ev.Version, ev.Tenant, ev.Ingestor, ev.Boot = ingest.Version, w.a.tenant, w.id.Ingestor, w.id.Boot
	if ev.Received.IsZero() {
		ev.Received = time.Now()
	}
	if ev.ID == "" {
		ev.ID = ingest.NewID(ev.Received)
	}
	whole := *ev
	if ev.Raw != nil {
		raw := *ev.Raw
		whole.Raw = &raw
	}
	val, err := ingest.Encode(ev, w.cfg.MaxEventBytes, payloads{a: w.a, stream: w.id}, "archive")
	if err != nil {
		return err
	}
	b, err := w.place(ev, val)
	if err != nil {
		// No segment has the event: remove its payloads, and give it back
		// whole.
		_ = w.a.dropPayloads(ctx, ev)
		*ev = whole
		return err
	}
	if ev.Queued != nil {
		ev.Queued()
	}
	return b.wait(ctx)
}

// AppendDeliveries writes the delivery results of earlier events of the
// partition as one event, and waits until it is committed.
func (w *Writer) AppendDeliveries(ctx context.Context, partition int, ds []flow.Delivery) error {
	now := time.Now()
	ev := &ingest.Event{
		Version: ingest.Version, ID: ingest.NewID(now), Tenant: w.a.tenant, Ingestor: w.id.Ingestor, Boot: w.id.Boot,
		Received: now, Protocol: ingest.ProtocolInternal, Transport: ingest.TransportInternal, Deliveries: ds,
	}
	b, err := w.add(w.parts[partition], ev, ev.Marshal())
	if err != nil {
		return err
	}
	return b.wait(ctx)
}

// wait waits until the segment is committed or ctx ends.
func (b *batch) wait(ctx context.Context) error {
	select {
	case <-b.done:
		return b.err
	case <-ctx.Done():
		return fmt.Errorf("%w: %w", ingest.ErrUnavailable, ctx.Err())
	}
}

// place adds the event to a segment and sets its partition. Events with a
// key go to the partition of the key. All others share one open segment:
// a segment for each partition would cost many small uploads.
func (w *Writer) place(ev *ingest.Event, val []byte) (*batch, error) {
	if key := ingest.Key(ev); key != nil {
		ev.Partition = Partition(key, len(w.parts))
		return w.add(w.parts[ev.Partition], ev, val)
	}
	w.freeMu.Lock()
	defer w.freeMu.Unlock()
	if !w.parts[w.free].has(w.freeBatch) {
		w.nextFree()
	}
	ev.Partition = w.free
	b, err := w.add(w.parts[w.free], ev, val)
	if err == nil {
		w.freeBatch = b
	}
	return b, err
}

// nextFree moves to the next partition whose commits keep up, or to the
// next one when none does. The caller holds freeMu.
func (w *Writer) nextFree() {
	n := len(w.parts)
	next := (w.free + 1) % n
	for i := range n {
		if p := (next + i) % n; w.parts[p].inflight.Load() < pipelineDepth {
			next = p
			break
		}
	}
	w.free = next
}

// has tells if b is the open segment of wp.
func (wp *wpart) has(b *batch) bool {
	wp.mu.Lock()
	defer wp.mu.Unlock()
	return b != nil && wp.cur == b
}

// add puts the event in the open segment of wp.
func (w *Writer) add(wp *wpart, ev *ingest.Event, val []byte) (*batch, error) {
	wp.mu.Lock()
	defer wp.mu.Unlock()
	if wp.closed {
		return nil, ErrClosed
	}
	full := wp.cur != nil && (wp.cur.bytes+len(val) > w.cfg.MaxSegmentBytes)
	if full && !wp.seal() {
		w.Stats.Backpressure.Add(1)
		return nil, fmt.Errorf("%w: %w", ingest.ErrUnavailable, ErrBackpressure)
	}
	if w.Stats.Pending.Load()+int64(len(val)) > int64(w.cfg.MaxPendingBytes) {
		w.Stats.Backpressure.Add(1)
		return nil, fmt.Errorf("%w: %w", ingest.ErrUnavailable, ErrBackpressure)
	}
	if wp.cur == nil {
		wp.cur = &batch{opened: time.Now(), sigs: map[string]int{}, done: make(chan struct{})}
	}
	b := wp.cur
	b.events = append(b.events, val)
	b.bytes += len(val)
	if ev.RawRef != nil || ev.CanonicalRef != nil {
		b.offloaded++
	}
	if len(ev.Deliveries) == 0 {
		b.sigs[string(ev.Signal)]++
	}
	if b.first.IsZero() || ev.Received.Before(b.first) {
		b.first = ev.Received
	}
	if ev.Received.After(b.last) {
		b.last = ev.Received
	}
	w.Stats.Pending.Add(int64(len(val)))
	if len(b.events) >= w.cfg.MaxSegmentEvents || b.bytes >= w.cfg.MaxSegmentBytes {
		wp.seal() // when the queue is full, the next event or the ager seals it
	}
	return b, nil
}

// seal hands the open segment to the flusher; false when the queue of
// the partition is full. The caller holds wp.mu.
func (wp *wpart) seal() bool {
	if wp.cur == nil {
		return true
	}
	b := wp.cur
	b.seq = wp.seq + 1 // before the send: the flusher reads it
	select {
	case wp.ch <- b:
		wp.seq++
		wp.cur = nil
		wp.inflight.Add(1)
		return true
	default:
		return false
	}
}

// ager seals the segments that are MaxSegmentAge old.
func (w *Writer) ager() {
	defer close(w.agerDone)
	t := time.NewTicker(max(w.cfg.MaxSegmentAge/2, time.Millisecond))
	defer t.Stop()
	for {
		select {
		case <-w.stop:
			return
		case now := <-t.C:
			for _, wp := range w.parts {
				wp.mu.Lock()
				// Group commit: while commits are slow (store latency),
				// the open segment grows instead of many small ones
				// queueing up. The size limits still seal it.
				if wp.cur != nil && !wp.closed && now.Sub(wp.cur.opened) >= w.cfg.MaxSegmentAge &&
					wp.inflight.Load() < pipelineDepth {
					wp.seal()
				}
				wp.mu.Unlock()
			}
		}
	}
}

// flusher commits the sealed segments of one partition. It uploads the
// data of several segments at the same time, which hides the latency of
// the store, but it writes the manifests strictly in order: a later
// segment never commits before an earlier one, and the stream has no
// gaps. A failed step is tried again until it works. When the writer
// stops first, the segment and all later ones fail.
func (w *Writer) flusher(wp *wpart) {
	ups := make(chan *upload, sealedQueue)
	done := make(chan struct{})
	go func() { w.committer(wp, ups); close(done) }()
	for b := range wp.ch {
		u := w.newUpload(wp.p, b)
		go func() { u.data <- w.retry(func() error { return w.a.putSegment(context.Background(), u.m, u.stored) }) }()
		ups <- u
	}
	close(ups)
	<-done
}

// upload is one sealed segment on its way to the store.
type upload struct {
	b      *batch
	m      Manifest
	stored []byte
	data   chan error // the result of the data upload
}

func (w *Writer) newUpload(p int, b *batch) *upload {
	raw := encodeSegment(b.events)
	size := int64(len(raw))
	raw = pack(raw)
	m := Manifest{
		Version: Version, Tenant: w.a.tenant, Partition: p, Stream: w.id, First: b.seq, Last: b.seq,
		Segment: w.a.segKey(p, w.id, b.seq), Events: len(b.events), Bytes: int64(len(raw)), RawBytes: size,
		SHA256: sha(raw), Offloaded: b.offloaded,
		Signals: b.sigs, FirstReceived: b.first.UTC(), LastReceived: b.last.UTC(),
	}
	return &upload{b: b, m: m, stored: raw, data: make(chan error, 1)}
}

// committer writes the manifests in segment order.
func (w *Writer) committer(wp *wpart, ups <-chan *upload) {
	var stopped error
	for u := range ups {
		err := <-u.data
		if stopped == nil && err != nil {
			stopped = err
		}
		if stopped == nil {
			stopped = w.retry(func() error {
				u.m.Created = time.Now().UTC()
				return w.a.createManifest(context.Background(), w.a.manKey(u.m.Partition, u.m.Stream, u.m.Last), u.m)
			})
		}
		b := u.b
		if stopped != nil {
			b.err = stopped
			w.Stats.Failed.Add(uint64(len(b.events)))
		} else {
			wp.tail.add(u.m)
			w.Stats.Events.Add(uint64(telemetry(b.sigs))) //nolint:gosec // a count
			w.Stats.Segments.Add(1)
			w.Stats.Bytes.Add(uint64(len(u.stored)))
			w.Stats.RawBytes.Add(uint64(u.m.RawBytes)) //nolint:gosec // a length
		}
		w.Stats.Pending.Add(-int64(b.bytes))
		wp.inflight.Add(-1)
		close(b.done)
	}
}

// retry runs step until it works, with a wait that doubles up to
// RetryMax. It stops when the writer stops, and at once on ErrCorrupt.
func (w *Writer) retry(step func() error) error {
	for wait := 50 * time.Millisecond; ; wait = min(2*wait, w.cfg.RetryMax) {
		err := step()
		if err == nil || errors.Is(err, ErrCorrupt) {
			return err
		}
		w.Stats.Retries.Add(1)
		select {
		case <-w.quit:
			return fmt.Errorf("%w: %w (last error: %w)", ingest.ErrUnavailable, ErrClosed, err)
		case <-time.After(wait):
		}
	}
}

// putSegment writes the segment data of m once. The store checks the
// data as it receives it (S3: Content-MD5; folder: fsync), and Create
// returns the stored size. A repeated write (after an unclear failure)
// finds the data of the first attempt and accepts it when it is equal.
func (a *Archive) putSegment(ctx context.Context, m Manifest, data []byte) error {
	o, err := a.st.Create(ctx, m.Segment, data)
	if errors.Is(err, objstore.ErrExists) {
		var stored []byte
		if stored, o, err = a.st.Get(ctx, m.Segment, int64(len(data))+1); err == nil && sha(stored) != m.SHA256 {
			return fmt.Errorf("%w: %s exists with other data", ErrCorrupt, m.Segment)
		}
	}
	if err != nil {
		return err
	}
	if o.Size != m.Bytes {
		_ = a.st.Delete(ctx, m.Segment)
		return fmt.Errorf("archive: %s has %d bytes, want %d", m.Segment, o.Size, m.Bytes)
	}
	return nil
}

// createManifest writes the manifest once. When it exists (the first
// attempt worked but its answer was lost), it must be the same segment.
func (a *Archive) createManifest(ctx context.Context, key string, m Manifest) error {
	data, err := jsonBytes(m)
	if err != nil {
		return err
	}
	_, err = a.st.Create(ctx, key, data)
	if !errors.Is(err, objstore.ErrExists) {
		return err
	}
	var got Manifest
	if err := a.getJSON(ctx, key, &got); err != nil {
		return err
	}
	if got.SHA256 != m.SHA256 || got.Segment != m.Segment {
		return fmt.Errorf("%w: manifest %s names another segment", ErrCorrupt, key)
	}
	return nil
}

// Close seals the open segments and waits until they are committed, or
// until ctx ends; then the waiting appends fail.
func (w *Writer) Close(ctx context.Context) {
	close(w.stop)
	<-w.agerDone
	for _, wp := range w.parts {
		w.closePart(ctx, wp)
	}
	done := make(chan struct{})
	go func() { w.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
	close(w.quit)
	<-done
}

// closePart hands the open segment of wp to its flusher and closes the
// queue. When the queue stays full until ctx ends, the segment fails.
func (w *Writer) closePart(ctx context.Context, wp *wpart) {
	wp.mu.Lock()
	defer wp.mu.Unlock()
	if wp.closed {
		return
	}
	wp.closed = true
	if b := wp.cur; b != nil {
		wp.cur = nil
		b.seq = wp.seq + 1
		select {
		case wp.ch <- b:
			wp.seq++
			wp.inflight.Add(1)
		case <-ctx.Done():
			b.err = fmt.Errorf("%w: %w", ingest.ErrUnavailable, ErrClosed)
			w.Stats.Failed.Add(uint64(len(b.events)))
			w.Stats.Pending.Add(-int64(b.bytes))
			close(b.done)
		}
	}
	close(wp.ch)
}

func jsonBytes(v any) ([]byte, error) { return json.MarshalIndent(v, "", "  ") }

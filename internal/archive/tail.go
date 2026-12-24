package archive

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/objstore"
)

// KafkaStream is the Ingestor of the stream of a Kafka log; its Boot names
// the topic. Its sequence numbers are the Kafka offsets plus one.
const KafkaStream = "_kafka"

// ErrOtherLog means that the shared storage belongs to another log than the
// config tells.
var ErrOtherLog = errors.New("the shared storage belongs to another log")

// logRecord names the log that the ingestors of the storage write to.
type logRecord struct {
	Kafka string `json:"kafka_topic"`
}

// CheckLog makes sure that all processes use the same log: the one of the
// Kafka topic, or the segments of the storage (topic ""). The first process
// with a topic writes the topic to the storage. Without this check, an
// analyzer could wait for segments while the ingestors write to Kafka.
func (a *Archive) CheckLog(ctx context.Context, topic string) error {
	key := a.key("log.json")
	if topic != "" {
		data, err := jsonBytes(logRecord{topic})
		if err != nil {
			return err
		}
		if _, err = a.st.Create(ctx, key, data); !errors.Is(err, objstore.ErrExists) {
			return err
		}
	}
	var got logRecord
	err := a.getJSON(ctx, key, &got)
	switch {
	case errors.Is(err, objstore.ErrNotFound) && topic == "":
		return nil
	case err != nil:
		return err
	case got.Kafka == topic:
		return nil
	}
	return fmt.Errorf("%w: the storage has the Kafka topic %q, the config has %q. "+
		"To change the log, let the analyzers process all events, stop all roles and remove the object %s",
		ErrOtherLog, got.Kafka, topic, key)
}

// Tail archives the events that an analyzer read from a Kafka log. It writes
// them in the same form as the compacted segments, so the retention and the
// history treat them alike. Only the owner of the lease of the partition has
// a Tail: the epoch in the CompactState fences an older owner.
//
// The archive has its own position, Last: it can be before or after the
// checkpoint. After a crash, the next owner reads the events after Last from
// Kafka again. One goroutine calls the methods.
type Tail struct {
	a  *Archive
	p  int
	st CompactState // after OpenTail, only the uploader uses it
	// last is the last event in a segment, also in an open one.
	last   uint64
	cur    *tailSegment
	ch     chan *tailSegment
	cancel context.CancelFunc
	done   chan struct{}
	onDone func(Manifest)
	lost   atomic.Bool
}

// tailChunk is how many bytes are compressed together.
const tailChunk = 1 << 20

// tailSegment is one segment in progress: its compressed chunks, in order.
type tailSegment struct {
	m       Manifest
	chunks  []*[]byte
	size    atomic.Int64 // the compressed size
	raw     atomic.Int64 // the size before compression, of the chunks
	wg      sync.WaitGroup
	recs    [][]byte // not compressed yet
	pending int
	opened  time.Time
}

// OpenTail takes the archive of stream s over for the lease l, and removes
// what an older owner did not commit. onDone gets each committed segment.
func (a *Archive) OpenTail(ctx context.Context, l *Lease, s Stream, onDone func(Manifest)) (*Tail, error) {
	st, err := a.compactState(ctx, l.Partition, s)
	if err != nil {
		return nil, err
	}
	if st, err = a.claimState(ctx, l, st, time.Now()); err != nil {
		return nil, err
	}
	if err := a.cleanCompaction(ctx, l.Partition, s, st.Last); err != nil {
		return nil, err
	}
	t := &Tail{
		a: a, p: l.Partition, st: st, last: st.Last, ch: make(chan *tailSegment, 1), done: make(chan struct{}),
		onDone: onDone,
	}
	run, cancel := context.WithCancel(context.WithoutCancel(ctx))
	t.cancel = cancel
	go t.upload(run)
	return t, nil
}

// Last is the last event that the tail has. Add ignores the events up to it.
func (t *Tail) Last() uint64 { return t.last }

// Lost tells that another analyzer took the archive of the partition over.
func (t *Tail) Lost() bool { return t.lost.Load() }

// Size is the compressed size of the open segment.
func (t *Tail) Size() int64 {
	if t.cur == nil {
		return 0
	}
	return t.cur.size.Load() + int64(t.cur.pending)
}

// Add adds the event ev at seq with the encoding rec. The tail keeps rec
// until it is compressed.
func (t *Tail) Add(seq uint64, ev *ingest.Event, rec []byte, now time.Time) {
	if seq <= t.last {
		return
	}
	if t.cur == nil {
		t.cur = &tailSegment{
			opened: now, m: Manifest{
				Version: Version, Tenant: t.a.tenant, Partition: t.p, Stream: t.st.Stream, First: t.last + 1,
				Epoch: t.st.Epoch, Signals: map[string]int{}, Compacted: true,
				FirstReceived: ev.Received, LastReceived: ev.Received,
			},
		}
	}
	s := t.cur
	t.last, s.m.Last = seq, seq
	s.m.Events++
	s.m.RawBytes += int64(len(rec))
	if ev.RawRef != nil || ev.CanonicalRef != nil {
		s.m.Offloaded++
	}
	if len(ev.Deliveries) == 0 {
		s.m.Signals[string(ev.Signal)]++
	}
	if ev.Received.Before(s.m.FirstReceived) {
		s.m.FirstReceived = ev.Received
	}
	if ev.Received.After(s.m.LastReceived) {
		s.m.LastReceived = ev.Received
	}
	s.recs = append(s.recs, rec)
	if s.pending += len(rec); s.pending >= tailChunk {
		s.pack()
	}
}

// pack compresses the waiting events in the background.
func (s *tailSegment) pack() {
	recs, first, out := s.recs, len(s.chunks) == 0, new([]byte)
	s.chunks = append(s.chunks, out)
	s.recs, s.pending = nil, 0
	s.wg.Go(func() {
		buf, _ := segBuffers.Get().(*[]byte)
		*buf = encodeSegment((*buf)[:0], recs)
		data := *buf
		if !first {
			data = data[len(segMagic):]
		}
		*out = pack(data)
		s.raw.Add(int64(len(data)))
		segBuffers.Put(buf)
		s.size.Add(int64(len(*out)))
	})
}

// Seal hands the open segment to the uploader when it has maxBytes before
// compression, or is older than maxAge. It returns false when the uploader is
// behind: the caller must not add more events now.
func (t *Tail) Seal(maxBytes int64, maxAge time.Duration, now time.Time) bool {
	if t.cur == nil || (t.cur.m.RawBytes < maxBytes && now.Sub(t.cur.opened) < maxAge) {
		return true
	}
	if len(t.cur.recs) > 0 {
		t.cur.pack()
	}
	select {
	case t.ch <- t.cur:
		t.cur = nil
		return true
	default:
		return false
	}
}

// Close stops the uploads. What is not committed is lost for this tail; the
// next owner reads it from Kafka again.
func (t *Tail) Close() {
	t.cancel()
	<-t.done
}

// upload writes and commits the sealed segments in order. It tries each one
// again until it works.
func (t *Tail) upload(ctx context.Context) {
	defer close(t.done)
	for {
		var s *tailSegment
		select {
		case <-ctx.Done():
			return
		case s = <-t.ch:
		}
		m, data := s.close(t.a)
		for wait := 100 * time.Millisecond; ; wait = min(2*wait, 5*time.Second) {
			err := t.commit(ctx, m, data)
			if err == nil {
				t.onDone(m)
				break
			}
			if ctx.Err() != nil {
				return
			}
			slog.WarnContext(ctx, "archive: write the events of the Kafka log", "partition", t.p, "err", err)
			if errors.Is(err, ErrLeaseLost) {
				t.lost.Store(true)
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}
}

// close joins the chunks of the segment and completes its manifest.
func (s *tailSegment) close(a *Archive) (m Manifest, data []byte) {
	s.wg.Wait()
	data = make([]byte, 0, s.size.Load())
	for _, c := range s.chunks {
		data = append(data, *c...)
	}
	s.chunks = nil
	m = s.m
	m.RawBytes = s.raw.Load()
	m.Bytes, m.SHA256, m.Created = int64(len(data)), sha(data), time.Now().UTC()
	m.FirstReceived, m.LastReceived = m.FirstReceived.UTC(), m.LastReceived.UTC()
	m.Segment = fmt.Sprintf("%s%s-%s-%d.seg",
		a.cmpPrefix(m.Partition, m.Stream), seqName(m.First), seqName(m.Last), m.Epoch)
	return m, data
}

// commit writes the segment and its manifest, then moves the commit point.
func (t *Tail) commit(ctx context.Context, m Manifest, data []byte) error {
	if err := t.a.writeCompacted(ctx, m, data); err != nil {
		return err
	}
	st, err := t.a.compactState(ctx, m.Partition, m.Stream)
	if err != nil {
		return err
	}
	if st.Epoch != t.st.Epoch || st.Analyzer != t.st.Analyzer {
		return fmt.Errorf("%w: another analyzer archives the partition", ErrLeaseLost)
	}
	st.Last, st.Updated = m.Last, m.Created
	return t.a.saveState(ctx, st)
}

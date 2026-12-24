package kafkalog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"runtime"
	"slices"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/par"
)

// These limit the compressed records that the client keeps for the analyzer.
// They bound its memory: one fetch for each broker waits in the client.
const (
	fetchBytes     = 4 << 20
	fetchPartBytes = 1 << 20
	// pollRecords limits the decoded events of one Poll: small events
	// compress very well.
	pollRecords = 2000
	// A broker answers when it has fetchMin new bytes or after fetchWait:
	// without this, it answers for each small batch of each ingestor, and
	// the requests take much of the CPU on both sides.
	fetchMin  = 256 << 10
	fetchWait = 100 * time.Millisecond
)

// Reader reads the partitions that an analyzer owns. One goroutine uses it.
type Reader struct {
	l      *Log
	cl     *kgo.Client
	paused map[int32]bool
}

// Record is one event of the log.
type Record struct {
	Seq uint64
	// Time is when the ingestor wrote the event.
	Time time.Time
	// Event is nil when the record is not a valid event (Err).
	Event *ingest.Event
	Err   error
	// Data is the encoding of the event.
	Data []byte
}

// Batch is the next records of one partition, in order.
type Batch struct {
	Partition int
	Records   []Record
	// Err is why the partition cannot be read: start it again.
	Err error
}

// NewReader makes a reader without partitions.
func (l *Log) NewReader() (*Reader, error) {
	cl, err := kgo.NewClient(append(l.opts[:len(l.opts):len(l.opts)],
		// An empty assignment makes a direct consumer: Start adds partitions.
		kgo.ConsumePartitions(map[string]map[int32]kgo.Offset{}),
		// The analyzer decides what an offset out of the range means.
		kgo.ConsumeResetOffset(kgo.NoResetOffset()),
		kgo.FetchMaxBytes(fetchBytes), kgo.FetchMaxPartitionBytes(fetchPartBytes),
		kgo.FetchMinBytes(fetchMin), kgo.FetchMaxWait(fetchWait),
	)...)
	if err != nil {
		return nil, fmt.Errorf("kafka_log: %w", err)
	}
	return &Reader{l: l, cl: cl, paused: map[int32]bool{}}, nil
}

// Close closes the connections.
func (r *Reader) Close() { r.cl.Close() }

// Start reads partition p after the sequence number after, also when it read
// the partition before.
func (r *Reader) Start(p int, after uint64) {
	r.Stop(p)
	at := kgo.NewOffset().At(int64(after))                                                //nolint:gosec // an offset
	r.cl.AddConsumePartitions(map[string]map[int32]kgo.Offset{r.l.topic: {int32(p): at}}) //nolint:gosec // at most 1024
}

// Stop ends the reads of partition p. A later Poll gives no records of it.
func (r *Reader) Stop(p int) {
	r.Pause(p, false)
	r.cl.RemoveConsumePartitions(map[string][]int32{r.l.topic: {int32(p)}}) //nolint:gosec // at most 1024
}

// Pause stops or resumes the reads of partition p. A Poll can still give the
// records that the client has already.
func (r *Reader) Pause(p int, on bool) {
	id := int32(p) //nolint:gosec // at most 1024
	if r.paused[id] == on {
		return
	}
	if on {
		r.paused[id] = true
		r.cl.PauseFetchPartitions(map[string][]int32{r.l.topic: {id}})
		return
	}
	delete(r.paused, id)
	r.cl.ResumeFetchPartitions(map[string][]int32{r.l.topic: {id}})
}

// Poll returns the next records of the started partitions. It waits for them
// until ctx ends. The client reads ahead while the caller works on them.
func (r *Reader) Poll(ctx context.Context) []Batch {
	got := map[int]*Batch{}
	r.cl.PollRecords(ctx, pollRecords).EachPartition(func(tp kgo.FetchTopicPartition) {
		if tp.Topic != r.l.topic {
			return // the end of ctx
		}
		p := int(tp.Partition)
		b := got[p]
		if b == nil {
			b = &Batch{Partition: p}
			got[p] = b
		}
		for _, rec := range tp.Records {
			b.Records = append(b.Records, Record{
				Seq: uint64(rec.Offset) + 1, Time: rec.Timestamp, Data: rec.Value, //nolint:gosec // an offset
			})
		}
		if tp.Err != nil && !errors.Is(tp.Err, context.Canceled) && !errors.Is(tp.Err, context.DeadlineExceeded) {
			slog.WarnContext(ctx, "kafka_log: read", "partition", p, "err", tp.Err)
			b.Err = tp.Err
		}
	})
	out := make([]Batch, 0, len(got))
	var todo []*Record
	for _, p := range slices.Sorted(maps.Keys(got)) {
		out = append(out, *got[p])
		for i := range got[p].Records {
			todo = append(todo, &got[p].Records[i])
		}
	}
	par.Each(len(todo), runtime.GOMAXPROCS(0), func(i int) { r.l.decode(todo[i]) })
	return out
}

func (l *Log) decode(r *Record) {
	data, err := l.unseal(r.Data)
	if err != nil {
		r.Err = err
		return
	}
	r.Data = data
	r.Event, r.Err = ingest.Unmarshal(data)
}

// Package kafkalog is the durable log between the ingestors and the
// analyzers on Kafka (docs/kafka-log.md). It takes the place of the segments
// that the ingestors write to the shared storage: the ingestors produce each
// event as one record, and the analyzers read the records and archive them.
//
// A partition of the topic is the partition of the shared storage with the
// same number. The analyzers own the partitions with the leases of package
// archive, and keep their positions in its checkpoints: no consumer group is
// necessary. The records of a partition are one archive.Stream, and the
// sequence number of a record is its offset plus one.
package kafkalog

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/compression"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/kafkaotlp"
	"github.com/eenchev/otel-swissknife/internal/objstore"
)

const (
	// defaultBatch is the default of max.message.bytes in Kafka.
	defaultBatch = 1048588
	// maxBatch bounds a batch, also when the topic allows more: a consumer
	// must read it in one piece.
	maxBatch = 8 << 20
	// batchRoom is the space for the headers of a batch and its record.
	batchRoom = 1 << 10
)

// Log is the topic of the log.
type Log struct {
	opts       []kgo.Opt
	topic      string
	partitions int
	stream     archive.Stream
	// batch is the largest record batch that the topic takes.
	batch  int
	cipher objstore.Cipher // nil: the records are not encrypted
	cl     *kgo.Client
	adm    *kadm.Client
}

// Open connects to the brokers of c and checks the topic: it must exist and
// have the partitions of the archive. cipher encrypts the records (nil: no).
func Open(ctx context.Context, c *config.KafkaLog, partitions int, cipher objstore.Cipher) (*Log, error) {
	opts, err := kafkaotlp.Options(c.Connection())
	if err != nil {
		return nil, fmt.Errorf("kafka_log: %w", err)
	}
	cl, err := kgo.NewClient(opts...)
	if err != nil {
		return nil, fmt.Errorf("kafka_log: %w", err)
	}
	l := &Log{
		opts: opts, topic: c.Topic, partitions: partitions, batch: defaultBatch, cipher: cipher, cl: cl,
		adm: kadm.NewClient(cl),
	}
	if err := l.check(ctx); err != nil {
		cl.Close()
		return nil, fmt.Errorf("kafka_log: topic %s: %w", c.Topic, err)
	}
	return l, nil
}

// Close closes the connections of the log, not those of its writer and
// reader.
func (l *Log) Close() { l.cl.Close() }

// Topic is the name of the topic.
func (l *Log) Topic() string { return l.topic }

// Stream is the stream of the topic in each partition. It has the id of the
// topic: a topic that somebody deleted and made again has new offsets, and
// starts with new checkpoints.
func (l *Log) Stream() archive.Stream { return l.stream }

func (l *Log) check(ctx context.Context) error {
	ts, err := l.adm.ListTopics(ctx, l.topic)
	if err != nil {
		return err
	}
	t := ts[l.topic]
	if t.Err != nil {
		return t.Err
	}
	if n := len(t.Partitions); n != l.partitions {
		return fmt.Errorf("it has %d partitions, but shared_storage.partitions is %d: they must be equal", n, l.partitions)
	}
	if t.ID == (kadm.TopicID{}) {
		return errors.New("the brokers give no topic id: Kafka 2.8 or later is necessary")
	}
	l.stream = archive.Stream{Ingestor: archive.KafkaStream, Boot: hex.EncodeToString(t.ID[:])}
	copies := len(t.Partitions[0].Replicas)
	conf := l.config(ctx)
	if n, err := strconv.Atoi(conf["max.message.bytes"]); err == nil && n > batchRoom {
		l.batch = min(n, maxBatch)
	}
	if insync, err := strconv.Atoi(conf["min.insync.replicas"]); copies < 2 || (err == nil && insync < 2) {
		slog.WarnContext(ctx, "kafka_log: the loss of one broker can lose accepted data: "+
			"use 3 replicas and min.insync.replicas=2", "topic", l.topic, "replicas", copies,
			"min_insync_replicas", conf["min.insync.replicas"])
	}
	return nil
}

// config reads the settings of the topic. Without the right to read them,
// the log uses the defaults of Kafka.
func (l *Log) config(ctx context.Context) map[string]string {
	out := map[string]string{}
	rs, err := l.adm.DescribeTopicConfigs(ctx, l.topic)
	if err == nil && len(rs) == 1 {
		err = rs[0].Err
		for _, c := range rs[0].Configs {
			if c.Value != nil {
				out[c.Key] = *c.Value
			}
		}
	}
	if err != nil {
		slog.WarnContext(ctx, "kafka_log: cannot read the settings of the topic, the defaults of Kafka apply",
			"topic", l.topic, "err", err)
	}
	return out
}

// Range is the records that a partition has now: the sequence numbers after
// Before, up to Last.
type Range struct{ Before, Last uint64 }

// Ranges reads the range of each partition.
func (l *Log) Ranges(ctx context.Context) ([]Range, error) {
	starts, err := l.adm.ListStartOffsets(ctx, l.topic)
	if err != nil {
		return nil, err
	}
	ends, err := l.adm.ListEndOffsets(ctx, l.topic)
	if err != nil {
		return nil, err
	}
	out := make([]Range, l.partitions)
	for p := range out {
		s, okS := starts.Lookup(l.topic, int32(p))
		e, okE := ends.Lookup(l.topic, int32(p))
		if err := errors.Join(s.Err, e.Err); err != nil || !okS || !okE {
			return nil, fmt.Errorf("kafka_log: offsets of partition %d: %w", p, errors.Join(err, ctx.Err()))
		}
		// The start is the offset of the first record, the end the offset
		// after the last one.
		out[p] = Range{uint64(max(s.Offset, 0)), uint64(max(e.Offset, 0))}
	}
	return out, nil
}

// Backlogs is the backlog of each partition after its checkpoint. It has no
// Segments, and its Bytes are unknown.
func (l *Log) Backlogs(ctx context.Context, cps []archive.Checkpoint) ([]archive.Backlog, error) {
	rs, err := l.Ranges(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]archive.Backlog, len(cps))
	after := map[int32]int64{}
	for p, cp := range cps {
		out[p] = archive.Backlog{Stream: l.stream, Checkpoint: cp.Seq}
		if n := int(rs[p].Last) - int(max(cp.Seq, rs[p].Before)); n > 0 { //nolint:gosec // offsets
			out[p].Events = n
			after[int32(p)] = max(cp.Received.UnixMilli()+1, 0)
		}
	}
	if len(after) == 0 {
		return out, nil
	}
	return out, l.oldest(ctx, after, out)
}

// oldest sets the Oldest of the backlogs: the time of the first record after
// the times in after.
func (l *Log) oldest(ctx context.Context, after map[int32]int64, out []archive.Backlog) error {
	req := kmsg.NewPtrListOffsetsRequest()
	t := kmsg.NewListOffsetsRequestTopic()
	t.Topic = l.topic
	for p, ms := range after {
		rp := kmsg.NewListOffsetsRequestTopicPartition()
		rp.Partition, rp.Timestamp = p, ms
		t.Partitions = append(t.Partitions, rp)
	}
	req.Topics = append(req.Topics, t)
	resp, err := req.RequestWith(ctx, l.cl)
	if err != nil {
		return err
	}
	for _, t := range resp.Topics {
		for _, p := range t.Partitions {
			if p.ErrorCode == 0 && p.Timestamp > 0 && int(p.Partition) < len(out) {
				out[p.Partition].Oldest = time.UnixMilli(p.Timestamp).UTC()
			}
		}
	}
	return nil
}

// seal makes the value of a record from an encoded event. Without a cipher,
// the client compresses the batches, which is better than each record alone.
func (l *Log) seal(val []byte) ([]byte, error) {
	if l.cipher == nil {
		return val, nil
	}
	return l.cipher.Seal(compression.Pack(val))
}

// maxEvent limits an event after decompression.
const maxEvent = 64 << 20

func (l *Log) unseal(val []byte) ([]byte, error) {
	if l.cipher == nil {
		return val, nil
	}
	data, err := l.cipher.Open(val)
	if err != nil {
		return nil, err
	}
	return compression.Unpack(data, maxEvent)
}

package receiver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/kafkaotlp"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// Kafka is the kind of the Kafka consumer in Status.
const Kafka = "kafka"

// kafkaConsumer reads OTLP messages from the topics of a consumer group.
// Kafka has no answer to wait for, so, as for UDP, the proxy forwards each
// message without waiting for the primary destination. In the standalone
// role, offsets are committed automatically. In the ingestor role
// (manual), the consumer commits the records of a fetch only after each
// record crossed the ingestion boundary.
type kafkaConsumer struct {
	cfg    config.KafkaReceiver
	client *kgo.Client
	topics map[string]model.Signal
	// patterns are the regex topics (a topic that starts with ^), in
	// signal order.
	patterns []topicPattern
	done     chan struct{}
	// quit stops the poll and the write retries of the manual mode;
	// cancel cancels ctx, the context of the poll.
	quit   chan struct{}
	ctx    context.Context
	cancel context.CancelFunc
	manual bool
	// cluster is the id of the source cluster, for the event ids (manual
	// mode).
	cluster string
	since   time.Time
	err     atomic.Pointer[string]
}

func (c *kafkaConsumer) setErr(s string) { c.err.Store(&s) }

// regexRefresh is how often a receiver with topic patterns looks for new
// topics.
const regexRefresh = 5 * time.Second

// ApplyKafka starts, restarts or (nil or disabled) stops the Kafka
// consumer. On failure a consumer that ran starts again.
func (r *Receivers) ApplyKafka(cfg *config.KafkaReceiver) error {
	if r.off != "" && cfg != nil && !cfg.Disabled {
		return fmt.Errorf("kafka receiver: %s", r.off)
	}
	r.mu.Lock()
	old, oldCfg := r.kafka, r.kafkaCfg
	r.kafka, r.kafkaCfg = nil, cfg
	r.mu.Unlock()
	if old != nil {
		old.stop()
	}
	if cfg == nil || cfg.Disabled {
		return nil
	}

	c, err := r.startKafka(*cfg)
	if err != nil {
		err = fmt.Errorf("kafka receiver: %w", err)
		if old == nil {
			return err
		}
		if c, _ = r.startKafka(old.cfg); c == nil {
			return err
		}
		cfg = oldCfg
	}
	r.mu.Lock()
	r.kafka, r.kafkaCfg = c, cfg
	r.mu.Unlock()
	if err != nil {
		return err
	}
	slog.Info("receiver consuming", "kind", Kafka, "brokers", cfg.Brokers, "group", cfg.GroupID)
	return nil
}

func (r *Receivers) startKafka(cfg config.KafkaReceiver) (*kafkaConsumer, error) {
	opts, err := kafkaotlp.Options(&cfg.Kafka)
	if err != nil {
		return nil, err
	}
	c := &kafkaConsumer{
		cfg: cfg, topics: map[string]model.Signal{}, done: make(chan struct{}), quit: make(chan struct{}),
		since: time.Now(), manual: r.boundary.Active(),
	}
	names, err := c.routeTopics()
	if err != nil {
		return nil, err
	}
	offset := kgo.NewOffset().AtEnd()
	if cfg.InitialOffset == "earliest" {
		offset = kgo.NewOffset().AtStart()
	}
	opts = append(opts, kgo.ConsumerGroup(cfg.GroupID), kgo.ConsumeTopics(names...), kgo.ConsumeResetOffset(offset))
	if c.manual {
		opts = append(opts, kgo.DisableAutoCommit(), kgo.BlockRebalanceOnPoll())
	}
	if len(c.patterns) > 0 {
		// New matching topics are found at each metadata refresh.
		opts = append(opts, kgo.ConsumeRegex(), kgo.MetadataMaxAge(regexRefresh))
	}
	if c.client, err = kgo.NewClient(opts...); err != nil {
		return nil, err
	}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	go r.consume(c)
	return c, nil
}

type topicPattern struct {
	re  *regexp.Regexp
	sig model.Signal
}

// routeTopics maps topics to signals and returns what to subscribe to. A
// topic that starts with ^ is a regex, as in the Collector; with one, the
// client subscribes by regex, so the plain topics are quoted.
func (c *kafkaConsumer) routeTopics() ([]string, error) {
	var names []string
	for _, s := range model.AllSignals {
		t := c.cfg.Topics.For(s)
		switch {
		case t == "":
			continue
		case strings.HasPrefix(t, "^"):
			re, err := regexp.Compile(t)
			if err != nil {
				return nil, err
			}
			c.patterns = append(c.patterns, topicPattern{re, s})
		default:
			if _, dup := c.topics[t]; dup {
				return nil, errors.New("each signal needs its own topic")
			}
			c.topics[t] = s
		}
		names = append(names, t)
	}
	switch all := c.cfg.Topics.All; {
	case all == "":
	case strings.HasPrefix(all, "^"):
		re, err := regexp.Compile(all)
		if err != nil {
			return nil, err
		}
		c.patterns = append(c.patterns, topicPattern{re, ""})
		names = append(names, all)
	default:
		if _, dup := c.topics[all]; !dup {
			c.topics[all] = ""
			names = append(names, all)
		}
	}
	if len(c.patterns) > 0 {
		for i, t := range names {
			if !strings.HasPrefix(t, "^") {
				names[i] = "^" + regexp.QuoteMeta(t) + "$"
			}
		}
	}
	return names, nil
}

// signal is the signal of a topic: a plain topic, else the first pattern
// that matches. Empty: the topic is "all", so the message tells.
func (c *kafkaConsumer) signal(topic string) model.Signal {
	if s, ok := c.topics[topic]; ok {
		return s
	}
	for _, p := range c.patterns {
		if p.re.MatchString(topic) {
			return p.sig
		}
	}
	return ""
}

func (r *Receivers) consume(c *kafkaConsumer) {
	defer close(c.done)
	// In manual mode a poll blocks rebalances until AllowRebalance; the
	// close leaves the group, which needs a rebalance.
	defer c.client.AllowRebalance()
	if c.manual && !c.findCluster() {
		return
	}
	for {
		fetches := c.client.PollFetches(c.ctx)
		if fetches.IsClientClosed() || c.ctx.Err() != nil {
			return
		}
		fetches.EachError(func(topic string, _ int32, err error) {
			slog.Warn("kafka receiver", "topic", topic, "err", err)
			c.setErr(err.Error())
		})
		if !c.manual {
			fetches.EachRecord(func(rec *kgo.Record) {
				c.setErr("")
				_ = r.handleKafka(c, rec, nil)
			})
			continue
		}
		if !r.consumeManual(c, fetches.Records()) {
			return
		}
	}
}

// findCluster reads the cluster id of the source brokers, with retries:
// an event id must not change after a restart. Brokers that have no
// cluster id (very old Kafka) give their sorted addresses. False when the
// consumer stops first.
func (c *kafkaConsumer) findCluster() bool {
	for wait := sourceRetry; ; wait = min(2*wait, 10*time.Second) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		resp, err := kmsg.NewPtrMetadataRequest().RequestWith(ctx, c.client)
		cancel()
		if err == nil {
			if resp.ClusterID != nil && *resp.ClusterID != "" {
				c.cluster = *resp.ClusterID
			} else {
				b := slices.Sorted(slices.Values(c.cfg.Brokers))
				c.cluster = strings.Join(b, ",")
			}
			return true
		}
		c.setErr("cluster id: " + err.Error())
		select {
		case <-c.quit:
			return false
		case <-time.After(wait):
		}
	}
}

// sourceRetry is the first wait before a record is written again; it
// doubles up to 10 s.
var sourceRetry = 200 * time.Millisecond

// maxWaiting is the most records of a fetch, or datagrams of a listener,
// that wait for their commit at the same time. They share the commits: one
// commit for each would limit the rate to a few in one second.
const maxWaiting = 1000

// consumeManual writes the records, with retries, and then commits
// them all. A record is never committed before its event crossed the
// boundary. The records get their place in the archive in order; only a
// record that is written again can come later. False when the consumer
// stops first.
func (r *Receivers) consumeManual(c *kafkaConsumer, recs []*kgo.Record) bool {
	defer c.client.AllowRebalance()
	ok := make([]bool, len(recs))
	sem := make(chan struct{}, maxWaiting)
	var wg sync.WaitGroup
	for i, rec := range recs {
		if c.stopping() {
			break
		}
		sem <- struct{}{}
		queued := make(chan struct{})
		next := sync.OnceFunc(func() { close(queued) })
		wg.Go(func() {
			defer func() { <-sem }()
			defer next()
			ok[i] = r.admitRecord(c, rec, next)
		})
		<-queued
	}
	wg.Wait()
	if i := slices.Index(ok, false); i >= 0 {
		// Commit the records before the first one that did not cross the
		// boundary: fewer duplicates after the restart.
		c.commit(recs[:i])
		return false
	}
	if len(recs) > 0 { // an empty fetch can come with an error
		c.setErr("")
	}
	c.commit(recs)
	return true
}

// stopping reports whether stop was called.
func (c *kafkaConsumer) stopping() bool {
	select {
	case <-c.quit:
		return true
	default:
		return false
	}
}

// admitRecord sends one record through the boundary, with retries;
// false when the consumer stops first. It calls next when the next record
// can start: this one has its place, or its first try failed.
func (r *Receivers) admitRecord(c *kafkaConsumer, rec *kgo.Record, next func()) bool {
	for wait := sourceRetry; ; wait = min(2*wait, 10*time.Second) {
		err := r.handleKafka(c, rec, next)
		if err == nil || errors.Is(err, ingest.ErrTooLarge) {
			return true
		}
		next()
		c.setErr(err.Error())
		select {
		case <-c.quit:
			return false
		case <-time.After(wait):
		}
	}
}

// commit commits the offsets of recs. A failed commit gives the records
// again after a restart or a rebalance: at least once.
func (c *kafkaConsumer) commit(recs []*kgo.Record) {
	if len(recs) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := c.client.CommitRecords(ctx, recs...); err != nil {
		c.setErr("commit: " + err.Error())
		return
	}
	ingest.Stats.SourceCommits.Add(1)
}

// maxKafkaMessage is the largest Kafka message that the receiver decodes:
// 16 MiB, the default request limit of the OTLP receivers.
const maxKafkaMessage = 16 << 20

// handleKafka decodes one record and sends it through the boundary. An
// error is a boundary error: the record was not accepted. A record that
// cannot be read is counted as rejected and skipped (nil). queued is
// ingest.Event.Queued.
func (r *Receivers) handleKafka(c *kafkaConsumer, rec *kgo.Record, queued func()) error {
	defer logPanic("a Kafka message", rec.Topic)
	sig := c.signal(rec.Topic)
	if len(rec.Value) > maxKafkaMessage {
		if sig == "" {
			sig = model.Traces
		}
		r.p.Rejected(sig, Kafka, stats.ReasonTooLarge)
		slog.Debug("Kafka message too large", "topic", rec.Topic, "offset", rec.Offset, "bytes", len(rec.Value))
		return nil
	}
	var msg proto.Message
	var err error
	if sig == "" {
		sig, msg, err = kafkaotlp.Detect(c.cfg.Encoding, rec.Value)
	} else {
		msg, err = kafkaotlp.Decode(c.cfg.Encoding, sig, rec.Value)
	}
	if err != nil {
		if sig == "" {
			sig = model.Traces // counted somewhere: the stats are per signal
		}
		r.p.Rejected(sig, Kafka, stats.ReasonDecode)
		slog.Debug("bad Kafka message", "topic", rec.Topic, "offset", rec.Offset, "err", err)
		return nil
	}
	var raw []byte
	if c.cfg.Encoding == config.EncodingProto {
		raw = rec.Value
	}
	headers := map[string][]string{}
	for _, h := range rec.Headers {
		k := strings.ToLower(h.Key)
		headers[k] = append(headers[k], string(h.Value))
	}
	peer := rec.Topic + "/" + strconv.Itoa(int(rec.Partition))
	meta := pipeline.Meta{Transport: Kafka, Peer: peer, Size: len(rec.Value), Headers: headers}
	in := &intake{sig: sig, msg: msg, raw: raw, meta: meta}
	if r.boundary.Active() {
		in.ev = kafkaEvent(c.cfg, c.cluster, rec)
		in.ev.Queued = queued
	}
	_, err = r.ingest(context.Background(), in)
	return err
}

// kafkaEvent is the source side of the event of a record. Its id comes
// from the cluster and the record position: a record that comes again gets
// the same id.
func kafkaEvent(cfg config.KafkaReceiver, cluster string, rec *kgo.Record) ingest.Event {
	enc := ingest.EncodingProtobuf
	ct := "application/x-protobuf"
	if cfg.Encoding == config.EncodingJSON {
		enc, ct = ingest.EncodingJSON, "application/json"
	}
	src := &ingest.KafkaSource{
		Cluster: cluster, Topic: rec.Topic, Partition: rec.Partition, Offset: rec.Offset, Key: rec.Key,
		Timestamp: rec.Timestamp, Group: cfg.GroupID,
	}
	for _, h := range rec.Headers {
		src.Headers = append(src.Headers, ingest.Header{Key: h.Key, Value: h.Value})
	}
	return ingest.Event{
		ID:        ingest.KafkaID(cluster, rec.Topic, rec.Partition, rec.Offset),
		RequestID: rec.Topic + "/" + strconv.Itoa(int(rec.Partition)) + "/" + strconv.FormatInt(rec.Offset, 10),
		Protocol:  ingest.ProtocolKafka, Transport: ingest.TransportKafka, Encoding: enc,
		Raw:   &ingest.Raw{Data: rec.Value, ContentType: ct, Boundary: ingest.BoundaryKafkaValue},
		Kafka: src,
	}
}

// KafkaConfig is the Kafka consumer config last applied (nil: none).
func (r *Receivers) KafkaConfig() *config.KafkaReceiver {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.kafkaCfg == nil {
		return nil
	}
	c := *r.kafkaCfg // a copy: the caller can change it
	return &c
}

// stop ends the poll first: the consumer can still commit what crossed
// the boundary. Then it closes the client.
func (c *kafkaConsumer) stop() {
	close(c.quit)
	c.cancel()
	<-c.done
	c.client.Close()
}

// kafkaStatus is the Kafka consumer's entry; Kafka is nil when none is
// configured. The caller holds r.mu.
func (r *Receivers) kafkaStatus() Status {
	st := Status{Kind: Kafka}
	if r.kafkaCfg == nil {
		return st
	}
	cfg := *r.kafkaCfg
	cfg.Kafka = *cfg.Redacted()
	st.Kafka, st.Address = &cfg, strings.Join(cfg.Brokers, ",")
	if c := r.kafka; c != nil {
		t := c.since
		st.Running, st.Since = true, &t
		if e := c.err.Load(); e != nil {
			st.Error = *e
		}
	}
	return st
}

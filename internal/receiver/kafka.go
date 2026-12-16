package receiver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/kafkaotlp"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
)

// Kafka is the kind of the Kafka consumer in Status.
const Kafka = "kafka"

// kafkaConsumer reads OTLP messages from the topics of a consumer group.
// Kafka has no answer to wait for, so, as for UDP, the proxy forwards each
// message without waiting for the primary destination. Offsets are
// committed automatically.
type kafkaConsumer struct {
	cfg    config.KafkaReceiver
	client *kgo.Client
	topics map[string]model.Signal
	done   chan struct{}
	since  time.Time
	err    atomic.Pointer[string]
}

func (c *kafkaConsumer) setErr(s string) { c.err.Store(&s) }

// ApplyKafka starts, restarts or (nil or disabled) stops the Kafka
// consumer.
func (r *Receivers) ApplyKafka(cfg *config.KafkaReceiver) error {
	r.mu.Lock()
	old := r.kafka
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
		return fmt.Errorf("kafka receiver: %w", err)
	}
	r.mu.Lock()
	r.kafka = c
	r.mu.Unlock()
	slog.Info("receiver consuming", "kind", Kafka, "brokers", cfg.Brokers, "group", cfg.GroupID)
	return nil
}

func (r *Receivers) startKafka(cfg config.KafkaReceiver) (*kafkaConsumer, error) {
	opts, err := kafkaotlp.Options(&cfg.Kafka)
	if err != nil {
		return nil, err
	}
	c := &kafkaConsumer{cfg: cfg, topics: map[string]model.Signal{}, done: make(chan struct{}), since: time.Now()}
	for _, s := range model.AllSignals {
		if t := cfg.Topics.For(s); t != "" {
			c.topics[t] = s
		}
	}
	if len(c.topics) < len(cfg.Topics.Signals()) {
		return nil, errors.New("each signal needs its own topic")
	}
	names := make([]string, 0, len(c.topics))
	for t := range c.topics {
		names = append(names, t)
	}
	offset := kgo.NewOffset().AtEnd()
	if cfg.InitialOffset == "earliest" {
		offset = kgo.NewOffset().AtStart()
	}
	opts = append(opts, kgo.ConsumerGroup(cfg.GroupID), kgo.ConsumeTopics(names...), kgo.ConsumeResetOffset(offset))
	if c.client, err = kgo.NewClient(opts...); err != nil {
		return nil, err
	}
	go r.consume(c)
	return c, nil
}

func (r *Receivers) consume(c *kafkaConsumer) {
	defer close(c.done)
	for {
		fetches := c.client.PollFetches(context.Background())
		if fetches.IsClientClosed() {
			return
		}
		fetches.EachError(func(topic string, _ int32, err error) {
			slog.Warn("kafka receiver", "topic", topic, "err", err)
			c.setErr(err.Error())
		})
		fetches.EachRecord(func(rec *kgo.Record) {
			c.setErr("")
			r.handleKafka(c, rec)
		})
	}
}

func (r *Receivers) handleKafka(c *kafkaConsumer, rec *kgo.Record) {
	sig := c.topics[rec.Topic]
	msg, err := kafkaotlp.Decode(c.cfg.Encoding, sig, rec.Value)
	if err != nil {
		r.p.Rejected(sig, Kafka)
		slog.Debug("bad Kafka message", "topic", rec.Topic, "offset", rec.Offset, "err", err)
		return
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
	r.p.Handle(sig, msg, raw, pipeline.Meta{Transport: Kafka, Peer: peer, Size: len(rec.Value), Headers: headers})
}

// KafkaConfig is the Kafka consumer config last applied (nil: none).
func (r *Receivers) KafkaConfig() *config.KafkaReceiver {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.kafkaCfg
}

func (c *kafkaConsumer) stop() {
	c.client.Close()
	<-c.done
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

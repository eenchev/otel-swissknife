package receiver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/kafkaotlp"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/stats"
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
	// patterns are the regex topics (a topic that starts with ^), in
	// signal order.
	patterns []topicPattern
	done     chan struct{}
	since    time.Time
	err      atomic.Pointer[string]
}

func (c *kafkaConsumer) setErr(s string) { c.err.Store(&s) }

// regexRefresh is how often a receiver with topic patterns looks for new
// topics.
const regexRefresh = 5 * time.Second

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
	names, err := c.routeTopics()
	if err != nil {
		return nil, err
	}
	offset := kgo.NewOffset().AtEnd()
	if cfg.InitialOffset == "earliest" {
		offset = kgo.NewOffset().AtStart()
	}
	opts = append(opts, kgo.ConsumerGroup(cfg.GroupID), kgo.ConsumeTopics(names...), kgo.ConsumeResetOffset(offset))
	if len(c.patterns) > 0 {
		// New matching topics are found at each metadata refresh.
		opts = append(opts, kgo.ConsumeRegex(), kgo.MetadataMaxAge(regexRefresh))
	}
	if c.client, err = kgo.NewClient(opts...); err != nil {
		return nil, err
	}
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

// maxKafkaMessage is the largest Kafka message that the receiver decodes:
// 16 MiB, the default request limit of the OTLP receivers.
const maxKafkaMessage = 16 << 20

func (r *Receivers) handleKafka(c *kafkaConsumer, rec *kgo.Record) {
	defer logPanic("a Kafka message", rec.Topic)
	sig := c.signal(rec.Topic)
	if len(rec.Value) > maxKafkaMessage {
		if sig == "" {
			sig = model.Traces
		}
		r.p.Rejected(sig, Kafka, stats.ReasonTooLarge)
		slog.Debug("Kafka message too large", "topic", rec.Topic, "offset", rec.Offset, "bytes", len(rec.Value))
		return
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

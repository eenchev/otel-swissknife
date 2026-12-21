package config

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// Kafka message encodings, as the Collector's Kafka receiver and exporter
// name them.
const (
	EncodingProto = "otlp_proto"
	EncodingJSON  = "otlp_json"
)

// DefaultKafkaTopics are the Collector's default topic names.
var DefaultKafkaTopics = KafkaTopics{
	Traces: "otlp_spans", Metrics: "otlp_metrics", Logs: "otlp_logs", Profiles: "otlp_profiles",
}

// Kafka is a Kafka client: the brokers, the topics, the message encoding,
// and optional TLS and SASL.
type Kafka struct {
	Brokers  []string    `yaml:"brokers" json:"brokers"`
	Topics   KafkaTopics `yaml:"topics,omitempty" json:"topics"`
	Encoding string      `yaml:"encoding,omitempty" json:"encoding"` // otlp_proto | otlp_json
	ClientID string      `yaml:"client_id,omitempty" json:"client_id,omitempty"`
	// TLS turns on TLS to the brokers; plaintext when nil. Insecure is
	// ignored here.
	TLS  *TLS       `yaml:"tls,omitempty" json:"tls,omitempty"`
	SASL *KafkaSASL `yaml:"sasl,omitempty" json:"sasl,omitempty"`
}

// KafkaTopics are the topic of each signal. An empty topic: that signal
// is not consumed or produced.
type KafkaTopics struct {
	Traces  string `yaml:"traces,omitempty" json:"traces,omitempty"`
	Metrics string `yaml:"metrics,omitempty" json:"metrics,omitempty"`
	Logs    string `yaml:"logs,omitempty" json:"logs,omitempty"`
	// Profiles is the topic of the development profiles signal.
	Profiles string `yaml:"profiles,omitempty" json:"profiles,omitempty"`
	// All (receiver only) is read for every signal: the receiver finds the
	// signal of each message from its content.
	All string `yaml:"all,omitempty" json:"all,omitempty"`
}

// For returns the topic of a signal.
func (t KafkaTopics) For(s model.Signal) string {
	switch s {
	case model.Traces:
		return t.Traces
	case model.Metrics:
		return t.Metrics
	case model.Logs:
		return t.Logs
	case model.Profiles:
		return t.Profiles
	}
	return ""
}

func (t KafkaTopics) list() []string { return []string{t.Traces, t.Metrics, t.Logs, t.Profiles, t.All} }

// hasRegex reports whether a topic is a regex (starts with ^).
func (t KafkaTopics) hasRegex() bool {
	for _, s := range t.list() {
		if strings.HasPrefix(s, "^") {
			return true
		}
	}
	return false
}

// Signals are the signals that have a topic.
func (t KafkaTopics) Signals() []model.Signal {
	var out []model.Signal
	for _, s := range model.AllSignals {
		if t.For(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

// KafkaSASL is SASL authentication: PLAIN, SCRAM-SHA-256 or SCRAM-SHA-512.
type KafkaSASL struct {
	Mechanism string `yaml:"mechanism" json:"mechanism"`
	Username  string `yaml:"username" json:"username"`
	Password  string `yaml:"password" json:"password"`
}

// KafkaReceiver consumes OTLP messages from Kafka.
type KafkaReceiver struct {
	Disabled bool `yaml:"disabled,omitempty" json:"disabled,omitempty"`
	Kafka    `yaml:",inline"`
	// GroupID is the consumer group (default otel-swissknife).
	GroupID string `yaml:"group_id,omitempty" json:"group_id"`
	// InitialOffset is where a new group starts: latest (default) or
	// earliest.
	InitialOffset string `yaml:"initial_offset,omitempty" json:"initial_offset"`
}

func (k *KafkaReceiver) normalize() error {
	if err := k.Kafka.normalize("receivers.kafka"); err != nil {
		return err
	}
	for _, t := range k.Topics.list() {
		if strings.HasPrefix(t, "^") {
			if _, err := regexp.Compile(t); err != nil {
				return fmt.Errorf("receivers.kafka: topic %q: %w", t, err)
			}
		}
	}
	if k.GroupID == "" {
		k.GroupID = "otel-swissknife"
	}
	switch k.InitialOffset {
	case "":
		k.InitialOffset = "latest"
	case "latest", "earliest":
	default:
		return errors.New("receivers.kafka: initial_offset must be latest or earliest")
	}
	return nil
}

func (k *Kafka) normalize(where string) error {
	if k == nil || len(k.Brokers) == 0 {
		return fmt.Errorf("%s: kafka.brokers is required", where)
	}
	if k.Topics == (KafkaTopics{}) {
		k.Topics = DefaultKafkaTopics
	}
	switch k.Encoding {
	case "":
		k.Encoding = EncodingProto
	case EncodingProto, EncodingJSON:
	default:
		return fmt.Errorf("%s: kafka.encoding must be otlp_proto or otlp_json", where)
	}
	return k.checkSASL(where)
}

// Redacted returns a copy with the SASL password hidden.
func (k *Kafka) Redacted() *Kafka {
	if k == nil || k.SASL == nil {
		return k
	}
	x, s := *k, *k.SASL
	s.Password = redactedValue
	x.SASL = &s
	return &x
}

// checkSASL checks the SASL mechanism, as normalize does.
func (k *Kafka) checkSASL(where string) error {
	s := k.SASL
	if s == nil {
		return nil
	}
	s.Mechanism = strings.ToUpper(s.Mechanism)
	switch s.Mechanism {
	case "PLAIN", "SCRAM-SHA-256", "SCRAM-SHA-512":
		return nil
	}
	return fmt.Errorf("%s: kafka.sasl.mechanism must be PLAIN, SCRAM-SHA-256 or SCRAM-SHA-512", where)
}

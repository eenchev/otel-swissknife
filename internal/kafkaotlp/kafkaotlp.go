// Package kafkaotlp connects to Kafka and encodes OTLP export requests as
// Kafka messages, the way the Collector's Kafka receiver and exporter do:
// one export request per message, as protobuf (otlp_proto) or OTLP/JSON
// (otlp_json).
package kafkaotlp

import (
	"fmt"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl/plain"
	"github.com/twmb/franz-go/pkg/sasl/scram"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
)

// Options are the client options for the brokers, TLS and SASL.
func Options(c *config.Kafka) ([]kgo.Opt, error) {
	opts := []kgo.Opt{kgo.SeedBrokers(c.Brokers...)}
	if c.ClientID != "" {
		opts = append(opts, kgo.ClientID(c.ClientID))
	} else {
		opts = append(opts, kgo.ClientID("otel-swissknife"))
	}
	if c.TLS != nil {
		tc, err := c.TLS.ClientConfig()
		if err != nil {
			return nil, fmt.Errorf("kafka TLS: %w", err)
		}
		opts = append(opts, kgo.DialTLSConfig(tc))
	}
	if s := c.SASL; s != nil {
		switch s.Mechanism {
		case "PLAIN":
			opts = append(opts, kgo.SASL(plain.Auth{User: s.Username, Pass: s.Password}.AsMechanism()))
		case "SCRAM-SHA-256":
			opts = append(opts, kgo.SASL(scram.Auth{User: s.Username, Pass: s.Password}.AsSha256Mechanism()))
		default:
			opts = append(opts, kgo.SASL(scram.Auth{User: s.Username, Pass: s.Password}.AsSha512Mechanism()))
		}
	}
	return opts, nil
}

// Encode returns the message value. raw (the protobuf bytes as received)
// is used as-is for otlp_proto when set.
func Encode(encoding string, msg proto.Message, raw []byte) ([]byte, error) {
	if encoding == config.EncodingJSON {
		return otlpjson.Marshal(msg)
	}
	if raw != nil {
		return raw, nil
	}
	return proto.Marshal(msg)
}

// Decode parses a message value as an export request of sig.
func Decode(encoding string, sig model.Signal, value []byte) (proto.Message, error) {
	msg := model.NewRequest(sig)
	var err error
	if encoding == config.EncodingJSON {
		err = otlpjson.Unmarshal(value, msg)
	} else {
		err = proto.Unmarshal(value, msg)
	}
	return msg, err
}

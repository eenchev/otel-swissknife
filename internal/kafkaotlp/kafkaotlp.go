// Package kafkaotlp connects to Kafka and encodes OTLP export requests as
// Kafka messages, the way the Collector's Kafka receiver and exporter do:
// one export request per message, as protobuf (otlp_proto) or OTLP/JSON
// (otlp_json).
package kafkaotlp

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl/plain"
	"github.com/twmb/franz-go/pkg/sasl/scram"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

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

// Detect decodes a message of unknown signal. For OTLP/JSON the top-level
// key tells the signal. Protobuf requests of all signals share field
// numbers, so Detect takes the first signal that parses with no unknown
// fields and with valid items (spans with 16-byte trace and 8-byte span
// IDs, metrics with a name and data). An empty request is traces.
func Detect(encoding string, value []byte) (model.Signal, proto.Message, error) {
	if encoding == config.EncodingJSON {
		sig, err := jsonSignal(value)
		if err != nil {
			return "", nil, err
		}
		msg, err := Decode(encoding, sig, value)
		return sig, msg, err
	}
	for _, sig := range model.AllSignals {
		msg, err := Decode(encoding, sig, value)
		if err == nil && !hasUnknown(msg.ProtoReflect()) && validItems(msg) {
			return sig, msg, nil
		}
	}
	return "", nil, errNotOTLP
}

var errNotOTLP = errors.New("the message is not an OTLP traces, metrics, logs or profiles export request")

func jsonSignal(value []byte) (model.Signal, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(value, &top); err != nil {
		return "", err
	}
	for key, sig := range map[string]model.Signal{
		"resourceSpans": model.Traces, "resource_spans": model.Traces,
		"resourceMetrics": model.Metrics, "resource_metrics": model.Metrics,
		"resourceLogs": model.Logs, "resource_logs": model.Logs,
		"resourceProfiles": model.Profiles, "resource_profiles": model.Profiles,
	} {
		if _, ok := top[key]; ok {
			return sig, nil
		}
	}
	if len(top) == 0 {
		return model.Traces, nil
	}
	return "", errNotOTLP
}

func validItems(msg proto.Message) bool {
	ok := true
	switch m := msg.(type) {
	case *coltracepb.ExportTraceServiceRequest:
		model.WalkTraces(m, func(v *model.View) {
			ok = ok && len(v.Span().GetTraceId()) == 16 && len(v.Span().GetSpanId()) == 8
		})
	case *colmetricspb.ExportMetricsServiceRequest:
		for _, rm := range m.GetResourceMetrics() {
			for _, sm := range rm.GetScopeMetrics() {
				for _, x := range sm.GetMetrics() {
					ok = ok && x.GetName() != "" && x.GetData() != nil
				}
			}
		}
	}
	return ok
}

// hasUnknown reports whether m or a message inside it has unknown fields.
func hasUnknown(m protoreflect.Message) bool {
	if len(m.GetUnknown()) > 0 {
		return true
	}
	found := false
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case fd.IsList() && fd.Message() != nil:
			l := v.List()
			for i := 0; i < l.Len() && !found; i++ {
				found = hasUnknown(l.Get(i).Message())
			}
		case fd.IsMap():
		case fd.Message() != nil:
			found = hasUnknown(v.Message())
		}
		return !found
	})
	return found
}

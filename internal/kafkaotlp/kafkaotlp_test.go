package kafkaotlp

import (
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
)

func TestOptions(t *testing.T) {
	for _, m := range []string{"PLAIN", "SCRAM-SHA-256", "SCRAM-SHA-512"} {
		c := &config.Kafka{Brokers: []string{"b:9092"}, ClientID: "me", TLS: &config.TLS{}, SASL: &config.KafkaSASL{Mechanism: m}}
		opts, err := Options(c)
		if err != nil || len(opts) != 4 {
			t.Errorf("%s: %d options, %v", m, len(opts), err)
		}
	}
	if _, err := Options(&config.Kafka{Brokers: []string{"b"}, TLS: &config.TLS{CAFile: "/no/such/file"}}); err == nil {
		t.Error("missing CA file accepted")
	}
}

func TestCodec(t *testing.T) {
	for _, enc := range []string{config.EncodingProto, config.EncodingJSON} {
		for _, sig := range model.AllSignals {
			msg := model.NewRequest(sig)
			b, err := Encode(enc, msg, nil)
			if err != nil {
				t.Fatal(err)
			}
			got, err := Decode(enc, sig, b)
			if err != nil || !proto.Equal(got, msg) {
				t.Errorf("%s %s: %v", enc, sig, err)
			}
		}
	}
	if b, _ := Encode(config.EncodingProto, nil, []byte("raw")); string(b) != "raw" {
		t.Error("raw bytes not used")
	}
	if _, err := Decode(config.EncodingJSON, model.Traces, []byte("{")); err == nil {
		t.Error("bad JSON accepted")
	}
}

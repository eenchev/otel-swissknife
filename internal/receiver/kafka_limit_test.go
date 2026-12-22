package receiver

import (
	"testing"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// A Kafka message over the limit is rejected as too large, not decoded.
func TestKafkaMessageTooLarge(t *testing.T) {
	r := newReceivers(t)
	c := &kafkaConsumer{topics: map[string]model.Signal{"otlp_logs": model.Logs}}
	r.handleKafka(c, &kgo.Record{Topic: "otlp_logs", Value: make([]byte, maxKafkaMessage+1)}, nil)
	r.handleKafka(c, &kgo.Record{Topic: "unknown", Value: make([]byte, maxKafkaMessage+1)}, nil)
	if got := r.p.Stats.Get(model.Logs).Summary().RejectedBy[stats.ReasonTooLarge]; got != 1 {
		t.Errorf("logs too large: %d", got)
	}
	if got := r.p.Stats.Get(model.Traces).Summary().RejectedBy[stats.ReasonTooLarge]; got != 1 {
		t.Errorf("unknown topic too large: %d", got)
	}
}

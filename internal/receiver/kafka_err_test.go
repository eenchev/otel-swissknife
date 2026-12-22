package receiver

import (
	"testing"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/eenchev/otel-swissknife/internal/config"
)

// An empty fetch keeps the error of the consumer; Main shows it.
func TestKafkaErrorStays(t *testing.T) {
	cl, err := kgo.NewClient(kgo.SeedBrokers("127.0.0.1:1"))
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	c := &kafkaConsumer{client: cl, quit: make(chan struct{})}
	c.setErr("unknown topic")
	if !newReceivers(t).consumeManual(c, nil) || *c.err.Load() != "unknown topic" {
		t.Errorf("error %q", *c.err.Load())
	}
}

// A bad change leaves the old consumer running, with its config.
func TestKafkaBadChange(t *testing.T) {
	r := newReceivers(t)
	good := &config.KafkaReceiver{
		Kafka:   config.Kafka{Brokers: []string{"127.0.0.1:1"}, Topics: config.KafkaTopics{Logs: "logs"}},
		GroupID: "g",
	}
	if err := r.ApplyKafka(good); err != nil {
		t.Fatal(err)
	}
	bad := *good
	bad.Topics.Traces = "^("
	if err := r.ApplyKafka(&bad); err == nil {
		t.Fatal("a bad pattern started")
	}
	if st := r.Status()[len(Kinds)]; !st.Running || st.Kafka.Topics.Traces != "" {
		t.Errorf("status %+v", st)
	}
	r.KafkaConfig().Disabled = true // a copy
	if r.KafkaConfig().Disabled {
		t.Error("a caller changed the config of the receiver")
	}
}

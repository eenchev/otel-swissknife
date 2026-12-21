package ingest

import (
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// The topic check marks a missing topic (replication 0) and a topic with
// one replica as weak, and the publisher closes while it waits.
func TestTopicCheck(t *testing.T) {
	cfg := config.Ingest{TopicPrefix: "t", Acks: "all", MaxEventSize: 1 << 20}
	c, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, cfg.Topic(model.Traces)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	Stats.topics.Store(nil)
	cfg.Kafka = &config.Kafka{Brokers: c.ListenAddrs()}
	p, err := NewKafkaPublisher(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	deadline := time.Now().Add(10 * time.Second)
	for Stats.topics.Load() == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	ds := *Stats.topics.Load()
	if len(ds) != len(model.AllSignals) {
		t.Fatalf("topics %+v", ds)
	}
	for _, d := range ds {
		want := 0
		if d.Topic == cfg.Topic(model.Traces) {
			want = 1
		}
		if d.ReplicationFactor != want || !d.Weak {
			t.Errorf("%+v, want replication %d and weak", d, want)
		}
	}
	logWeak(ds) // both messages
}

// When the brokers do not answer, the check waits, and Close ends it.
func TestTopicCheckStops(t *testing.T) {
	old := topicRetry
	topicRetry = time.Hour
	defer func() { topicRetry = old }()
	cfg := config.Ingest{
		TopicPrefix: "t", Acks: "leader", MaxEventSize: 1 << 20,
		Kafka: &config.Kafka{Brokers: []string{"127.0.0.1:1"}},
	}
	p, err := NewKafkaPublisher(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { p.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("Close does not return")
	}
}

package config

import (
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/storage"
)

func TestIngestValidate(t *testing.T) {
	k := &Kafka{Brokers: []string{"b:9092"}}
	cases := []struct {
		name string
		in   Ingest
		err  string
	}{
		{"default", Ingest{}, ""},
		{"bad role", Ingest{Role: "x"}, "ingest.role"},
		{"no brokers", Ingest{Role: RoleIngestor}, "brokers"},
		{"ingestor", Ingest{Role: RoleIngestor, Kafka: k}, ""},
		{"bad acks", Ingest{Role: RoleIngestor, Kafka: k, Acks: "one"}, "acks"},
		{"bad offset", Ingest{Role: RoleIngestor, Kafka: k, InitialOffset: "x"}, "initial_offset"},
		{"bad prefix", Ingest{Role: RoleIngestor, Kafka: k, TopicPrefix: "a b"}, "topic_prefix"},
		{"bad sasl", Ingest{Role: RoleIngestor, Kafka: &Kafka{Brokers: k.Brokers, SASL: &KafkaSASL{Mechanism: "x"}}}, "sasl"},
		{"worker needs archive", Ingest{Role: RoleWorker, Kafka: k}, "archive is required"},
		{"archive on ingestor", Ingest{Role: RoleIngestor, Kafka: k, Archive: &IngestStore{Type: "file", Dir: "d"}}, "only the worker"},
		{"worker", Ingest{Role: RoleWorker, Kafka: k, Archive: &IngestStore{Type: "file", Dir: "d"}}, ""},
		{"bad archive type", Ingest{Role: RoleWorker, Kafka: k, Archive: &IngestStore{Type: "x"}}, "archive.type"},
		{"s3 without bucket", Ingest{Role: RoleWorker, Kafka: k, Archive: &IngestStore{Type: "s3"}}, "bucket"},
		{"payload file without dir", Ingest{Role: RoleIngestor, Kafka: k, PayloadStore: &IngestStore{Type: "file"}}, "needs dir"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.in.validate("")
			if tc.err == "" && err != nil || tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)) {
				t.Errorf("got %v, want %q", err, tc.err)
			}
		})
	}
	in := Ingest{Role: RoleWorker, Kafka: k, Archive: &IngestStore{Type: "file"}}
	if err := in.validate("/data"); err != nil || in.Archive.Dir != "/data/ingress" || in.Acks != "all" ||
		in.TopicPrefix != DefaultIngestTopicPrefix || in.GroupID == "" || in.Dedup == 0 || !in.RawOn() {
		t.Errorf("defaults %v %+v", err, in)
	}
}

func TestIngestTopicsMustDiffer(t *testing.T) {
	c := Default()
	c.Ingest = Ingest{Role: RoleIngestor, Kafka: &Kafka{Brokers: []string{"b"}}, TopicPrefix: "x"}
	c.Receivers.Kafka = &KafkaReceiver{Kafka: Kafka{Brokers: []string{"b"}, Topics: KafkaTopics{Traces: "x.traces"}}}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "internal topic") {
		t.Errorf("same topic: %v", err)
	}
	c.Receivers.Kafka.Topics = KafkaTopics{All: "^x\\..*"}
	if err := c.Validate(); err == nil {
		t.Error("regex topic not checked")
	}
	c.Receivers.Kafka.Topics = KafkaTopics{Traces: "otlp_spans"}
	if err := c.Validate(); err != nil {
		t.Errorf("other topics: %v", err)
	}
}

func TestIngestRedacted(t *testing.T) {
	c := Default()
	c.Ingest = Ingest{
		Kafka:        &Kafka{Brokers: []string{"b"}, SASL: &KafkaSASL{Password: "p"}},
		Archive:      &IngestStore{Type: "s3", S3: &storage.S3Config{Bucket: "b", SecretKey: "s"}},
		PayloadStore: &IngestStore{Type: "s3", S3: &storage.S3Config{Bucket: "b", SecretKey: "s"}},
	}
	r := c.Redacted().Ingest
	if r.Kafka.SASL.Password != redactedValue || r.Archive.S3.SecretKey != redactedValue ||
		r.PayloadStore.S3.SecretKey != redactedValue || c.Ingest.Archive.S3.SecretKey != "s" {
		t.Errorf("%+v", r)
	}
}

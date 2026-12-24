// Package kafkalogtest gives the tests a Kafka log in the test process.
package kafkalogtest

import (
	"testing"

	"github.com/twmb/franz-go/pkg/kfake"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/kafkalog"
	"github.com/eenchev/otel-swissknife/internal/objstore"
)

// Topic is the topic of the fake brokers.
const Topic = config.DefaultKafkaLogTopic

// Brokers starts a fake broker that has the topic with the partitions.
func Brokers(tb testing.TB, partitions int) *kfake.Cluster {
	tb.Helper()
	c, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(int32(partitions), Topic)) //nolint:gosec // small
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(c.Close)
	return c
}

// Config is the config of a log on the brokers.
func Config(c *kfake.Cluster) *config.KafkaLog {
	return &config.KafkaLog{Brokers: c.ListenAddrs(), Topic: Topic}
}

// Open opens the log of the brokers.
func Open(tb testing.TB, c *kfake.Cluster, partitions int, cipher objstore.Cipher) *kafkalog.Log {
	tb.Helper()
	l, err := kafkalog.Open(tb.Context(), Config(c), partitions, cipher)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(l.Close)
	return l
}

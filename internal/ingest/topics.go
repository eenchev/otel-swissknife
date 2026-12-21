package ingest

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// TopicDurability is the replication of one internal topic.
type TopicDurability struct {
	Topic             string `json:"topic"`
	ReplicationFactor int    `json:"replication_factor"`
	MinInsyncReplicas int    `json:"min_insync_replicas"`
	// Weak is true when the topic loses events if one broker fails:
	// replication under 3 or min.insync.replicas under 2.
	Weak bool `json:"weak"`
}

// describeTopics reads the replication factor and min.insync.replicas of
// the topics. A topic that the brokers do not tell is left out.
func describeTopics(ctx context.Context, c *kgo.Client, topics []string) []TopicDurability {
	meta := kmsg.NewPtrMetadataRequest()
	for _, t := range topics {
		mt := kmsg.NewMetadataRequestTopic()
		mt.Topic = kmsg.StringPtr(t)
		meta.Topics = append(meta.Topics, mt)
	}
	mresp, err := meta.RequestWith(ctx, c)
	if err != nil {
		return nil
	}
	rf := map[string]int{}
	for _, t := range mresp.Topics {
		if t.Topic != nil && len(t.Partitions) > 0 {
			rf[*t.Topic] = len(t.Partitions[0].Replicas)
		}
	}
	dc := kmsg.NewPtrDescribeConfigsRequest()
	for _, t := range topics {
		r := kmsg.NewDescribeConfigsRequestResource()
		r.ResourceType, r.ResourceName, r.ConfigNames = kmsg.ConfigResourceTypeTopic, t, []string{"min.insync.replicas"}
		dc.Resources = append(dc.Resources, r)
	}
	isr := map[string]int{}
	if dresp, err := dc.RequestWith(ctx, c); err == nil {
		for _, r := range dresp.Resources {
			for _, cfg := range r.Configs {
				if cfg.Name == "min.insync.replicas" && cfg.Value != nil {
					isr[r.ResourceName], _ = strconv.Atoi(*cfg.Value)
				}
			}
		}
	}
	var out []TopicDurability
	for _, t := range topics {
		n, ok := rf[t]
		if !ok {
			continue
		}
		d := TopicDurability{Topic: t, ReplicationFactor: n, MinInsyncReplicas: isr[t]}
		d.Weak = n < 3 || d.MinInsyncReplicas < 2
		out = append(out, d)
	}
	return out
}

// warnWeakTopics logs each internal topic that cannot keep an
// acknowledged event when one broker fails.
func (p *KafkaPublisher) warnWeakTopics() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	topics := make([]string, 0, len(model.AllSignals))
	for _, s := range model.AllSignals {
		topics = append(topics, p.cfg.Topic(s))
	}
	ds := describeTopics(ctx, p.c, topics)
	Stats.topics.Store(&ds)
	for _, d := range ds {
		if d.Weak {
			slog.Warn("ingest: an internal topic is not durable against one broker failure; use replication 3 and "+
				"min.insync.replicas 2", "topic", d.Topic, "replication_factor", d.ReplicationFactor,
				"min_insync_replicas", d.MinInsyncReplicas)
		}
	}
}

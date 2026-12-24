package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"log"
	"math"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
)

// The topics of the demo: the default topic names of the Collector.
const (
	spansTopic = "otlp_spans"
	logsTopic  = "otlp_logs"
)

// logPartitions are those of the durable log of the distributed demo
// (shared_storage.partitions in demo/distributed).
const logPartitions = 8

// tick is the time between two produce steps.
const tick = 250 * time.Millisecond

// loop is the length of the demo loop: the wave repeats each loop.
const loop = 60 * time.Second

type kafka struct {
	cluster *kfake.Cluster
	client  *kgo.Client
	addr    string
}

// startKafka starts a one-broker cluster on 127.0.0.1:port and a producer.
func startKafka(port int) (*kafka, error) {
	c, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.Ports(port), kfake.SeedTopics(1, spansTopic, logsTopic),
		kfake.SeedTopics(logPartitions, config.DefaultKafkaLogTopic))
	if err != nil {
		return nil, fmt.Errorf("kafka broker: %w", err)
	}
	addrs := c.ListenAddrs()
	cl, err := kgo.NewClient(kgo.SeedBrokers(addrs...), kgo.ClientID("demofeed"))
	if err != nil {
		c.Close()
		return nil, fmt.Errorf("kafka producer: %w", err)
	}
	return &kafka{cluster: c, client: cl, addr: addrs[0]}, nil
}

func (k *kafka) close() {
	k.client.Close()
	k.cluster.Close()
}

// waveRate is the rate at the time t: a wave of 30 s around the mean.
func waveRate(mean float64, t time.Duration, phase float64) float64 {
	x := 2 * math.Pi * float64(t%loop) / float64(loop/2)
	return mean * (1 + 0.6*math.Sin(x+phase))
}

// produce writes traces and logs at a wave rate until ctx ends. It writes
// one export request per message, as the Collector's Kafka exporter does.
func (k *kafka) produce(ctx context.Context, mean float64, now func() time.Time) {
	start := now()
	var spans, logs float64
	t := time.NewTicker(tick)
	defer t.Stop()
	for n := 0; ; n++ {
		at := now().Sub(start)
		spans += waveRate(mean, at, 0) * tick.Seconds()
		logs += waveRate(mean, at, 1.6) * tick.Seconds()
		for ; spans >= 1; spans-- {
			k.send(ctx, spansTopic, traces(now(), n))
		}
		for ; logs >= 1; logs-- {
			k.send(ctx, logsTopic, logRecords(now(), n))
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (k *kafka) send(ctx context.Context, topic string, m proto.Message) {
	b, err := proto.Marshal(m)
	if err != nil {
		log.Printf("encode: %v", err)
		return
	}
	k.client.Produce(ctx, &kgo.Record{Topic: topic, Value: b}, func(_ *kgo.Record, err error) {
		if err != nil && ctx.Err() == nil {
			log.Printf("produce to %s: %v", topic, err)
		}
	})
}

func str(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

func randomID(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

// worker is the resource of the made-up Kafka consumer service.
var worker = &resourcepb.Resource{Attributes: []*commonpb.KeyValue{
	str("service.name", "inventory"),
	str("service.version", "3.2.0"),
	str("k8s.namespace.name", "shop"),
	str("k8s.pod.name", "inventory-6c8d7f9b4-m4k2p"),
}}

// failed reports whether the n-th step is an error: one step in ten.
func failed(n int) bool { return n%10 == 9 }

func nanos(t time.Time) uint64 { return uint64(t.UnixNano()) }

// traces is a consumer span of an order event and its database span.
func traces(now time.Time, n int) *coltracepb.ExportTraceServiceRequest {
	trace, parent := randomID(16), randomID(8)
	status := &tracepb.Status{Code: tracepb.Status_STATUS_CODE_OK}
	if failed(n) {
		status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR, Message: "stock too low"}
	}
	start := now.Add(-40 * time.Millisecond)
	spans := []*tracepb.Span{
		{
			TraceId: trace, SpanId: parent, Name: "orders process", Kind: tracepb.Span_SPAN_KIND_CONSUMER,
			StartTimeUnixNano: nanos(start), EndTimeUnixNano: nanos(now), Status: status,
			Attributes: []*commonpb.KeyValue{
				str("messaging.system", "kafka"),
				str("messaging.destination.name", "orders"),
				str("messaging.operation.type", "process"),
				str("messaging.consumer.group.name", "inventory"),
			},
		},
		{
			TraceId: trace, SpanId: randomID(8), ParentSpanId: parent, Name: "UPDATE stock",
			Kind:              tracepb.Span_SPAN_KIND_CLIENT,
			StartTimeUnixNano: nanos(start.Add(5 * time.Millisecond)), EndTimeUnixNano: nanos(now.Add(-5 * time.Millisecond)),
			Status: &tracepb.Status{Code: tracepb.Status_STATUS_CODE_OK},
			Attributes: []*commonpb.KeyValue{
				str("db.system.name", "postgresql"),
				str("db.operation.name", "UPDATE"),
				str("db.collection.name", "stock"),
			},
		},
	}
	return &coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{
		Resource: worker,
		ScopeSpans: []*tracepb.ScopeSpans{{
			Scope: &commonpb.InstrumentationScope{Name: "io.opentelemetry.kafka-clients"}, Spans: spans,
		}},
	}}}
}

// orderAt is the number of the order at a time. demo/src/seed.ts makes the
// same numbers, so all signals of the demo show the same orders.
func orderAt(t time.Time) int64 { return 40_000 + t.UnixMilli()/250%50_000 }

// logRecords is the log of one order event.
func logRecords(now time.Time, n int) *collogspb.ExportLogsServiceRequest {
	order := orderAt(now)
	sev, text := logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "INFO"
	body := fmt.Sprintf("stock reserved for order %d", order)
	if failed(n) {
		sev, text = logspb.SeverityNumber_SEVERITY_NUMBER_ERROR, "ERROR"
		body = fmt.Sprintf("stock too low for order %d", order)
	}
	rec := &logspb.LogRecord{
		TimeUnixNano: nanos(now), SeverityNumber: sev, SeverityText: text,
		Body:       &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: body}},
		Attributes: []*commonpb.KeyValue{str("messaging.destination.name", "orders")},
	}
	return &collogspb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{
		Resource: worker,
		ScopeLogs: []*logspb.ScopeLogs{{
			Scope: &commonpb.InstrumentationScope{Name: "inventory.logger"}, LogRecords: []*logspb.LogRecord{rec},
		}},
	}}}
}

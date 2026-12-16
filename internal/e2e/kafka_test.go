package e2e

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/receiver"
)

func fakeKafka(t *testing.T) []string {
	t.Helper()
	c, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.AllowAutoTopicCreation())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c.ListenAddrs()
}

// OTLP goes from one proxy through Kafka to another: the first produces,
// the second consumes, in each encoding.
func TestKafkaRoundTrip(t *testing.T) {
	for _, enc := range []string{config.EncodingProto, config.EncodingJSON} {
		t.Run(enc, func(t *testing.T) {
			brokers := fakeKafka(t)
			kc := config.Kafka{Brokers: brokers, Encoding: enc, Topics: config.KafkaTopics{Traces: "spans-" + enc}}
			out := config.Destination{
				Name: "kafka", Type: config.TypeKafka, Kafka: &kc, Timeout: config.Duration(5 * time.Second),
				ForwardHeaders: []string{"x-tenant"},
			}
			producer := start(t, "primary", out)
			consumer := start(t, "async")
			rc := &config.KafkaReceiver{Kafka: kc, InitialOffset: "earliest"}
			if err := (&config.Config{Receivers: config.Receivers{Kafka: rc}}).Validate(); err != nil {
				t.Fatal(err)
			}
			if err := consumer.recv.ApplyKafka(rc); err != nil {
				t.Fatal(err)
			}
			if _, err := exportTraces(t, producer.grpcAddr, sampleTraces(), "x-tenant", "acme"); err != nil {
				t.Fatal(err)
			}
			eventually(t, "spans consumed from Kafka", func() bool {
				return consumer.p.Stats.Get(model.Traces).Summary().Items == 2
			})
			req := consumer.p.Requests[model.Traces].Recent(1)[0]
			if req.Transport != "kafka" || !strings.HasPrefix(req.Peer, "spans-"+enc+"/") || req.Headers["x-tenant"] != "acme" {
				t.Errorf("request %+v", req)
			}
			var kafkaStatus bool
			for _, s := range consumer.recv.Status() {
				kafkaStatus = kafkaStatus || (s.Kind == "kafka" && s.Running && s.Address == brokers[0])
			}
			if !kafkaStatus {
				t.Errorf("status %+v", consumer.recv.Status())
			}
			if err := consumer.recv.ApplyKafka(nil); err != nil || consumer.recv.Status()[len(receiver.Kinds)].Kafka != nil {
				t.Errorf("stop: %v %+v", err, consumer.recv.Status())
			}
		})
	}
}

// A bad message is counted as rejected and skipped.
func TestKafkaBadMessage(t *testing.T) {
	brokers := fakeKafka(t)
	consumer := start(t, "async")
	rc := &config.KafkaReceiver{Kafka: config.Kafka{Brokers: brokers}, InitialOffset: "earliest"}
	if err := (&config.Config{Receivers: config.Receivers{Kafka: rc}}).Validate(); err != nil {
		t.Fatal(err)
	}
	cl, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.AllowAutoTopicCreation())
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if err := cl.ProduceSync(t.Context(), &kgo.Record{Topic: "otlp_logs", Value: []byte{0xff, 0xff}}).FirstErr(); err != nil {
		t.Fatal(err)
	}
	if err := consumer.recv.ApplyKafka(rc); err != nil {
		t.Fatal(err)
	}
	eventually(t, "rejected message", func() bool {
		return consumer.p.Stats.Get(model.Logs).Summary().Rejected == 1
	})
}

func put(t *testing.T, url, body string) int {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPut, url, strings.NewReader(body))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

// The API starts the Kafka consumer, hides the SASL password and keeps it
// when the UI sends it back as <redacted>.
func TestKafkaAPI(t *testing.T) {
	brokers := fakeKafka(t)
	n := start(t, "async")
	base := n.api.URL + "/api/v1/receivers/kafka"
	body := `{"brokers":["` + brokers[0] + `"],"sasl":{"mechanism":"PLAIN","username":"u","password":"secret"}}`
	if code := put(t, base, body); code != http.StatusOK {
		t.Fatalf("put: %d", code)
	}
	if code := put(t, base, strings.Replace(body, "secret", "<redacted>", 1)); code != http.StatusOK {
		t.Fatalf("put redacted: %d", code)
	}
	if p := n.recv.KafkaConfig().SASL.Password; p != "secret" {
		t.Errorf("password %q", p)
	}
	var list struct{ Receivers []receiver.Status }
	getJSON(t, n.api.URL+"/api/v1/receivers", &list)
	k := list.Receivers[len(list.Receivers)-1]
	if !k.Running || k.Kafka.SASL.Password != "<redacted>" || k.Kafka.GroupID != "otel-swissknife" {
		t.Errorf("status %+v", k)
	}
	if code := put(t, base, `{"brokers":[]}`); code != http.StatusBadRequest {
		t.Errorf("no brokers: %d", code)
	}
	_ = n.recv.ApplyKafka(nil)

	dest := `{"name":"k","type":"kafka","kafka":{"brokers":["` + brokers[0] + `"],"sasl":{"mechanism":"PLAIN","username":"u","password":"%s"}}}`
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, n.api.URL+"/api/v1/destinations",
		strings.NewReader(strings.Replace(dest, "%s", "pw", 1)))
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("add: %v %v", err, res)
	}
	res.Body.Close()
	if code := put(t, n.api.URL+"/api/v1/destinations/k", strings.Replace(dest, "%s", "<redacted>", 1)); code != http.StatusOK {
		t.Fatalf("update: %d", code)
	}
	if c := n.p.Forward.Configs()[0]; c.Kafka.SASL.Password != "pw" {
		t.Errorf("destination password %q", c.Kafka.SASL.Password)
	}
}

// A topic that starts with ^ is a regex: the receiver reads every matching
// topic, also one made later, and routes it by the pattern.
func TestKafkaTopicRegex(t *testing.T) {
	brokers := fakeKafka(t)
	consumer := start(t, "async")
	rc := &config.KafkaReceiver{InitialOffset: "earliest", Kafka: config.Kafka{
		Brokers: brokers, Topics: config.KafkaTopics{Traces: "^spans-.*", Logs: "logs.x"},
	}}
	if err := (&config.Config{Receivers: config.Receivers{Kafka: rc}}).Validate(); err != nil {
		t.Fatal(err)
	}
	cl, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.AllowAutoTopicCreation())
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	spans, _ := proto.Marshal(sampleTraces())
	logs, _ := proto.Marshal(model.NewRequest(model.Logs))
	produce := func(topic string, v []byte) {
		if err := cl.ProduceSync(t.Context(), &kgo.Record{Topic: topic, Value: v}).FirstErr(); err != nil {
			t.Fatal(err)
		}
	}
	produce("spans-a", spans)
	produce("logs.x", logs)
	produce("logsXx", logs) // "." is literal in a plain topic: not read
	if err := consumer.recv.ApplyKafka(rc); err != nil {
		t.Fatal(err)
	}
	produce("spans-b", spans)
	eventually(t, "spans from both topics", func() bool {
		return consumer.p.Stats.Get(model.Traces).Summary().Items == 4
	})
	eventually(t, "logs from the plain topic", func() bool {
		return consumer.p.Stats.Get(model.Logs).Summary().Requests == 1
	})
	if n := consumer.p.Stats.Get(model.Logs).Summary().Requests; n != 1 {
		t.Errorf("logs requests %d", n)
	}
}

// topics.all reads matching topics for every signal; the receiver finds
// each message's signal from its content.
func TestKafkaTopicAll(t *testing.T) {
	brokers := fakeKafka(t)
	consumer := start(t, "async")
	rc := &config.KafkaReceiver{InitialOffset: "earliest", Kafka: config.Kafka{
		Brokers: brokers, Topics: config.KafkaTopics{All: "^otel-.*"},
	}}
	if err := (&config.Config{Receivers: config.Receivers{Kafka: rc}}).Validate(); err != nil {
		t.Fatal(err)
	}
	cl, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.AllowAutoTopicCreation())
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	spans, _ := proto.Marshal(sampleTraces())
	metrics, _ := proto.Marshal(&colmetricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{
		ScopeMetrics: []*metricspb.ScopeMetrics{{Metrics: []*metricspb.Metric{{
			Name: "up", Data: &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{DataPoints: []*metricspb.NumberDataPoint{{}}}},
		}}}},
	}}})
	for topic, v := range map[string][]byte{"otel-a": spans, "otel-b": metrics, "otel-c": {0xff}} {
		if err := cl.ProduceSync(t.Context(), &kgo.Record{Topic: topic, Value: v}).FirstErr(); err != nil {
			t.Fatal(err)
		}
	}
	if err := consumer.recv.ApplyKafka(rc); err != nil {
		t.Fatal(err)
	}
	eventually(t, "spans, the metric and the rejected message", func() bool {
		return consumer.p.Stats.Get(model.Traces).Summary().Items == 2 &&
			consumer.p.Stats.Get(model.Metrics).Summary().Items == 1 &&
			consumer.p.Stats.Get(model.Traces).Summary().Rejected == 1
	})
}

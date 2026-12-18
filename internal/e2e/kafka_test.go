package e2e

import (
	"encoding/json"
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

// kafkaWait is the wait for a consumer: the join of a consumer group can
// take more than 5 s on a busy CI runner with -race.
const kafkaWait = 20 * time.Second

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
			eventuallyWithin(t, kafkaWait, "spans consumed from Kafka", func() bool {
				return consumer.p.Stats.Get(model.Traces).Summary().Items == 2
			})
			eventually(t, "the request log", func() bool { return len(consumer.p.Requests[model.Traces].Recent(1)) == 1 })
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
	eventuallyWithin(t, kafkaWait, "rejected message", func() bool {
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

// The API switches the Kafka receiver of the config file off and on, hides
// the SASL password, and keeps it when the UI sends it back as <redacted>.
// Brokers and topics come only from the config file.
func TestKafkaAPI(t *testing.T) {
	brokers := fakeKafka(t)
	sasl := &config.KafkaSASL{Mechanism: "PLAIN", Username: "u", Password: "pw"}
	kd := config.Destination{Name: "k", Type: config.TypeKafka, Kafka: &config.Kafka{Brokers: brokers, SASL: sasl}}
	if err := kd.Normalize(); err != nil {
		t.Fatal(err)
	}
	n := start(t, "async", kd)
	base := n.api.URL + "/api/v1/receivers/kafka"
	if code, _ := postJSON(t, base+"/enable", nil); code != http.StatusNotFound {
		t.Errorf("no Kafka receiver in the file: %d", code)
	}
	rc := &config.KafkaReceiver{Kafka: config.Kafka{Brokers: brokers, SASL: &config.KafkaSASL{
		Mechanism: "PLAIN", Username: "u", Password: "secret",
	}}}
	if err := (&config.Config{Receivers: config.Receivers{Kafka: rc}}).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := n.recv.ApplyKafka(rc); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.recv.ApplyKafka(nil) })
	kafka := func() receiver.Status {
		var list struct{ Receivers []receiver.Status }
		getJSON(t, n.api.URL+"/api/v1/receivers", &list)
		return list.Receivers[len(list.Receivers)-1]
	}
	if code, out := postJSON(t, base+"/disable", nil); code != http.StatusOK || kafka().Running {
		t.Fatalf("disable: %d %s", code, out)
	}
	if code, out := postJSON(t, base+"/enable", nil); code != http.StatusOK {
		t.Fatalf("enable: %d %s", code, out)
	}
	if k := kafka(); !k.Running || k.Kafka.SASL.Password != "<redacted>" || n.recv.KafkaConfig().SASL.Password != "secret" {
		t.Errorf("status %+v", k)
	}

	// The group, the topics and the encoding can change; the brokers cannot.
	rb, err := json.Marshal(n.recv.KafkaConfig())
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(strings.Replace(string(rb), `"secret"`, `"<redacted>"`, 1), `"otel-swissknife"`, `"g2"`, 1)
	if code := put(t, base, changed); code != http.StatusOK || n.recv.KafkaConfig().GroupID != "g2" ||
		n.recv.KafkaConfig().SASL.Password != "secret" {
		t.Errorf("change the group: %d %+v", code, n.recv.KafkaConfig())
	}
	if code := put(t, base, strings.ReplaceAll(changed, brokers[0], "127.0.0.1:1")); code != http.StatusForbidden {
		t.Errorf("new brokers for the receiver: %d", code)
	}

	body, err := json.Marshal(kd)
	if err != nil {
		t.Fatal(err)
	}
	redacted := strings.Replace(string(body), `"password":"pw"`, `"password":"<redacted>"`, 1)
	if code := put(t, n.api.URL+"/api/v1/destinations/k", redacted); code != http.StatusOK {
		t.Fatalf("update: %d", code)
	}
	slower := strings.Replace(redacted, `"timeout":"10s"`, `"timeout":"7s"`, 1)
	if code := put(t, n.api.URL+"/api/v1/destinations/k", slower); code != http.StatusOK || n.p.Forward.Configs()[0].Timeout.D() != 7*time.Second {
		t.Errorf("change the timeout: %d", code)
	}
	if c := n.p.Forward.Configs()[0]; c.Kafka.SASL.Password != "pw" {
		t.Errorf("destination password %q", c.Kafka.SASL.Password)
	}
	other := strings.ReplaceAll(redacted, brokers[0], "127.0.0.1:1")
	if code := put(t, n.api.URL+"/api/v1/destinations/k", other); code != http.StatusForbidden {
		t.Errorf("new brokers at runtime: %d", code)
	}
	if code, _ := postJSON(t, n.api.URL+"/api/v1/destinations", json.RawMessage(strings.Replace(redacted, `"k"`, `"k2"`, 1))); code != http.StatusForbidden {
		t.Errorf("new Kafka destination at runtime: %d", code)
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
	// A topic that is not in the first metadata answer is found only at
	// the next refresh, as in TestKafkaTopicAll.
	eventuallyWithin(t, 3*regexRefreshForTest, "spans from the first topic", func() bool {
		return consumer.p.Stats.Get(model.Traces).Summary().Items == 2
	})
	// A topic made later is found at the next metadata refresh.
	produce("spans-b", spans)
	eventuallyWithin(t, 3*regexRefreshForTest, "spans from both topics", func() bool {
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
	// A topic can miss the first metadata fetch; the next refresh finds it.
	eventuallyWithin(t, 3*regexRefreshForTest, "spans, the metric and the rejected message", func() bool {
		return consumer.p.Stats.Get(model.Traces).Summary().Items == 2 &&
			consumer.p.Stats.Get(model.Metrics).Summary().Items == 1 &&
			consumer.p.Stats.Get(model.Traces).Summary().Rejected == 1
	})
}

// regexRefreshForTest is the receiver's metadata refresh for topic
// patterns.
const regexRefreshForTest = 5 * time.Second

package config

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
)

func overridesBase(t *testing.T) *Config {
	t.Helper()
	c := Default()
	c.Receivers.HTTP = Listener{Listen: "0.0.0.0:4318", Tokens: []string{"t"}, CORS: &CORS{AllowedOrigins: []string{"*"}}}
	c.Receivers.Kafka = &KafkaReceiver{Kafka: Kafka{Brokers: []string{"k:9092"}, SASL: &KafkaSASL{
		Mechanism: "PLAIN", Username: "u", Password: "p",
	}}}
	c.Destinations = []Destination{
		{Name: "a", Endpoint: "a:4317", Primary: true, Headers: map[string]string{"k": "v"}},
		{Name: "lb", LoadBalance: &LoadBalance{Endpoints: []string{"b:4317", "c:4317"}}, Batch: &Batch{}},
		{Name: "k", Type: TypeKafka, Kafka: &Kafka{Brokers: []string{"k:9092"}}},
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	return c
}

// A change of a config becomes a tuning; the tuning applied on the
// deployment config gives the wanted config again.
func TestTuningRoundTrip(t *testing.T) {
	base := overridesBase(t)
	var s DesiredSettings
	edit := func(i int, change func(*Destination)) Destination {
		cur, err := clone(base)
		if err != nil {
			t.Fatal(err)
		}
		d := cur.Destinations[i]
		change(&d)
		if err := d.Normalize(); err != nil {
			t.Fatal(err)
		}
		if s.Destinations == nil {
			s.Destinations = map[string]DestinationTuning{}
		}
		s.Destinations[d.Name] = DestinationTuning{}.Change(base.Destinations[i], d)
		return d
	}
	want := []Destination{
		edit(0, func(d *Destination) {
			d.Signals, d.Primary, d.ForwardHeaders = []model.Signal{model.Logs}, false, []string{"authorization"}
			d.Timeout, d.Compression, d.Queue.Size = Duration(time.Second), "gzip", 7
			d.Faults = &Faults{ErrorPercent: 5}
		}),
		edit(1, func(d *Destination) {
			d.LoadBalance = &LoadBalance{Endpoints: d.LoadBalance.Endpoints, Routing: "round_robin", DNSInterval: Duration(time.Minute)}
			d.Primary = true
		}),
		edit(2, func(d *Destination) {
			d.Kafka = &Kafka{Brokers: d.Kafka.Brokers, Encoding: EncodingJSON, Topics: KafkaTopics{Traces: "t2"}}
		}),
	}
	l := base.Receivers.HTTP
	l.Disabled, l.MaxRequestSize, l.CORS = true, 9, nil
	k := *base.Receivers.Kafka
	k.Disabled, k.GroupID, k.InitialOffset = true, "g2", "earliest"
	s.Receivers = map[string]ReceiverTuning{
		"http": ReceiverTuning{}.ListenerChange(base.Receivers.HTTP, l), "kafka": ReceiverTuning{}.KafkaChange(*base.Receivers.Kafka, k),
	}
	s.Blackholes = map[string]DestinationTuning{"hole": {Faults: &Faults{Latency: Duration(time.Second)}}}
	got, err := ApplyDesired(base, RoleIngestor, DesiredSettings{}, s)
	if err != nil {
		t.Fatal(err)
	}
	for i, w := range want {
		if !reflect.DeepEqual(got.Destinations[i], w) {
			t.Errorf("destination %s:\n got %+v\nwant %+v", w.Name, got.Destinations[i], w)
		}
	}
	if h := got.Destinations[3]; h.Name != "hole" || h.Type != TypeBlackhole || h.Faults == nil {
		t.Errorf("black hole %+v", h)
	}
	if !reflect.DeepEqual(got.Receivers.HTTP, l) || !reflect.DeepEqual(*got.Receivers.Kafka, k) {
		t.Errorf("receivers %+v %+v", got.Receivers.HTTP, got.Receivers.Kafka)
	}
	// No change: no tuning. An earlier tuning stays.
	if d := (DestinationTuning{}).Change(base.Destinations[1], base.Destinations[1]); d != (DestinationTuning{}) {
		t.Errorf("tuning without a change: %+v", d)
	}
	old := DestinationTuning{Disabled: new(Disabled(true))}
	if d := old.Change(base.Destinations[0], base.Destinations[0]); d.Disabled != old.Disabled {
		t.Error("the earlier tuning is gone")
	}
}

func TestOverridesRefuse(t *testing.T) {
	dest := func(name string, tu DestinationTuning) DesiredSettings {
		return DesiredSettings{Destinations: map[string]DestinationTuning{name: tu}}
	}
	recv := func(kind string, tu ReceiverTuning) DesiredSettings {
		return DesiredSettings{Receivers: map[string]ReceiverTuning{kind: tu}}
	}
	for want, s := range map[string]DesiredSettings{
		"no load balancing":     dest("a", DestinationTuning{Routing: new("service")}),
		"not a Kafka":           dest("a", DestinationTuning{Encoding: new(EncodingJSON)}),
		"both primary":          {Destinations: map[string]DestinationTuning{"a": {Primary: new(true)}, "k": {Primary: new(true)}}},
		"has a destination":     {Blackholes: map[string]DestinationTuning{"a": {}}},
		"only for the kafka":    recv("http", ReceiverTuning{GroupID: new("g")}),
		"has no max_request":    recv("kafka", ReceiverTuning{MaxRequestSize: new(ByteSize(3 << 20))}),
		"only the http":         recv("grpc", ReceiverTuning{CORS: &CORS{AllowedOrigins: []string{"*"}}}),
		"initial_offset must":   recv("kafka", ReceiverTuning{InitialOffset: new("middle")}),
		"routing must be trace": dest("lb", DestinationTuning{Routing: new("random")}),
	} {
		if _, err := ApplyDesired(overridesBase(t), RoleIngestor, DesiredSettings{}, s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", want, err)
		}
	}
	if err := CheckTuning("x", DestinationTuning{Routing: new("service"), Topics: &KafkaTopics{Traces: "t"}}); err != nil {
		t.Error(err)
	}
}

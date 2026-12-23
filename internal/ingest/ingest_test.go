package ingest

import (
	"bytes"
	"context"
	"errors"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
)

func fullEvent() *Event {
	return &Event{
		Version: Version, ID: "e1", Tenant: "default", Ingestor: "ing", Boot: "b", RequestID: "r1",
		Received: time.Unix(1700000000, 123), Signal: model.Traces, Protocol: ProtocolKafka,
		Transport: TransportKafka, Encoding: EncodingJSON, Receiver: "kafka",
		Raw: &Raw{
			Data: []byte("{}"), ContentType: "application/json", ContentEncoding: "gzip", Decoded: true,
			Boundary: BoundaryKafkaValue,
		},
		Canonical: []byte{1, 2, 3}, Items: 7, Peer: "p", UserAgent: "ua",
		Headers: map[string]string{"a": "1", "b": "2"}, NoCapture: true, SelfTelemetry: true,
		Kafka: &KafkaSource{
			Cluster: "c", Topic: "t", Partition: 3, Offset: 99, Key: []byte("k"),
			Headers: []Header{{Key: "h", Value: []byte("v")}}, Timestamp: time.Unix(1700000001, 0), Group: "g",
		},
		Arrow:        &ArrowSource{StreamID: "s", BatchID: -1, Seq: 2, Requests: 3},
		RawOmitted:   "disabled",
		RawRef:       &Ref{Store: "s3", Key: "k1", Size: 10, SHA256: "ab"},
		CanonicalRef: &Ref{Store: "file", Key: "k2", Size: 3, SHA256: "cd"},
	}
}

func TestWireRoundTrip(t *testing.T) {
	in := fullEvent()
	out, err := Unmarshal(in.Marshal())
	if err != nil {
		t.Fatal(err)
	}
	if !in.Received.Equal(out.Received) || !in.Kafka.Timestamp.Equal(out.Kafka.Timestamp) {
		t.Errorf("times %v %v", out.Received, out.Kafka.Timestamp)
	}
	out.Received, out.Kafka.Timestamp = in.Received, in.Kafka.Timestamp
	if !reflect.DeepEqual(in, out) {
		t.Errorf("got %+v\nwant %+v", out, in)
	}
}

func TestWireCompatibility(t *testing.T) {
	ev := &Event{Version: Version, ID: "x", Signal: model.Logs}
	// A field of a later minor version is skipped.
	b := protowire.AppendString(protowire.AppendTag(ev.Marshal(), 99, protowire.BytesType), "new")
	b = protowire.AppendFixed32(protowire.AppendTag(b, 98, protowire.Fixed32Type), 1)
	got, err := Unmarshal(b)
	if err != nil || got.ID != "x" || got.Signal != model.Logs {
		t.Errorf("%+v %v", got, err)
	}
	ev.Version = 2
	if _, err := Unmarshal(ev.Marshal()); !errors.Is(err, ErrVersion) {
		t.Errorf("version 2: %v", err)
	}
	if _, err := Unmarshal([]byte{0xff}); err == nil {
		t.Error("garbage decoded")
	}
}

func TestIDs(t *testing.T) {
	now := time.Now()
	a, b := NewID(now), NewID(now.Add(time.Millisecond))
	if len(a) != 32 || a == b || a[:12] > b[:12] {
		t.Errorf("ids %s %s", a, b)
	}
	id := KafkaID("c", "t", 1, 2)
	if id != KafkaID("c", "t", 1, 2) || id == KafkaID("c2", "t", 1, 2) || id == KafkaID("c", "t", 1, 3) {
		t.Error("kafka ids are not stable or not unique")
	}
	labels := map[string]*Event{
		"otlp_grpc":               {Protocol: ProtocolOTLP, Transport: TransportGRPC},
		"jaeger_udp":              {Protocol: ProtocolJaeger, Transport: TransportUDP},
		"otel_arrow":              {Protocol: ProtocolArrow, Transport: TransportGRPC},
		"prometheus_remote_write": {Protocol: ProtocolPrometheus, Transport: TransportHTTP},
	}
	for want, ev := range labels {
		if ev.SourceLabel() != want {
			t.Errorf("%s: %s", want, ev.SourceLabel())
		}
	}
	if Key(&Event{ID: "i"}) != nil || string(Key(&Event{Arrow: &ArrowSource{StreamID: "s"}})) != "s" ||
		string(Key(&Event{Kafka: &KafkaSource{Topic: "t", Partition: 2}})) != "t/2" {
		t.Error("partition keys")
	}
}

type memPayloads map[string][]byte

func (m memPayloads) Put(key string, data []byte) error { m[key] = data; return nil }

func (m memPayloads) Get(key string, _ int64) ([]byte, error) {
	b, ok := m[key]
	if !ok {
		return nil, errors.New("not found")
	}
	return b, nil
}

func TestEncodeOffload(t *testing.T) {
	big := bytes.Repeat([]byte("x"), 4000)
	ev := func() *Event {
		return &Event{
			Version: Version, ID: "e", Signal: model.Traces, Received: time.Unix(1700000000, 0),
			Raw: &Raw{Data: big}, Canonical: big,
		}
	}
	if _, err := Encode(ev(), 1000, nil, ""); !errors.Is(err, ErrTooLarge) {
		t.Errorf("no store: %v", err)
	}
	store := memPayloads{}
	e := ev()
	b, err := Encode(e, 1000, store, "file")
	if err != nil || len(b) > 1000 || e.RawRef == nil || e.CanonicalRef == nil || e.Canonical != nil {
		t.Fatalf("offload: %v %d %+v", err, len(b), e)
	}
	if !strings.HasPrefix(e.CanonicalRef.Key, "payloads/v1/traces/2023/11/14/e.") {
		t.Errorf("key %s", e.CanonicalRef.Key)
	}
	got, _ := Unmarshal(b)
	if err := Resolve(got, store); err != nil || !bytes.Equal(got.Canonical, big) {
		t.Errorf("resolve: %v", err)
	}
	// Only the raw payload goes when that is enough.
	e = ev()
	e.Canonical = []byte("small")
	if _, err := Encode(e, 1000, store, "file"); err != nil || e.RawRef == nil || e.CanonicalRef != nil {
		t.Errorf("raw only: %v %+v", err, e)
	}
	// A changed payload fails its check.
	got.Canonical = nil
	if err := store.Put(got.CanonicalRef.Key, []byte("changed")); err != nil {
		t.Fatal(err)
	}
	if err := Resolve(got, store); err == nil {
		t.Error("sha256 not checked")
	}
	if err := Resolve(got, nil); err == nil {
		t.Error("no store: no error")
	}
	// Even without its payloads, an event can be too large.
	e = ev()
	e.Headers = map[string]string{"h": string(big)}
	if _, err := Encode(e, 1000, store, "file"); !errors.Is(err, ErrTooLarge) {
		t.Errorf("headers too large: %v", err)
	}
}

type fakeApp struct {
	got []*Event
	err error
}

func (f *fakeApp) Append(_ context.Context, ev *Event) error {
	f.got = append(f.got, ev)
	return f.err
}

func TestBoundary(t *testing.T) {
	var none *Boundary
	if none.Active() || none.KeepsRaw() {
		t.Error("nil boundary is active")
	}
	app := &fakeApp{}
	b := NewBoundary(app, false, time.Second)
	ev := &Event{Raw: &Raw{Data: []byte("x")}, Protocol: ProtocolOTLP, Transport: TransportGRPC}
	if err := b.Admit(t.Context(), ev); err != nil {
		t.Fatal(err)
	}
	if ev.ID == "" || ev.RequestID != ev.ID || ev.Raw != nil || ev.RawOmitted != "disabled" || ev.Received.IsZero() ||
		len(app.got) != 1 {
		t.Errorf("%+v", ev)
	}
	if !NewBoundary(app, true, time.Second).KeepsRaw() {
		t.Error("raw")
	}
	app.err = errors.New("down")
	if err := b.Admit(t.Context(), &Event{Protocol: ProtocolJaeger, Transport: TransportUDP}); !errors.Is(err,
		ErrUnavailable) {
		t.Errorf("not unavailable: %v", err)
	}
	app.err = ErrTooLarge
	if err := b.Admit(t.Context(), &Event{}); !errors.Is(err, ErrTooLarge) || errors.Is(err, ErrUnavailable) {
		t.Errorf("too large: %v", err)
	}
	if c := Stats.ByProtocol()["jaeger_udp"]; c.Failed == 0 {
		t.Errorf("jaeger_udp %+v", c)
	}
	if c := Stats.ByProtocol()["otlp_grpc"]; c.Accepted == 0 {
		t.Errorf("otlp_grpc %+v", c)
	}
	if msg, at := Stats.LastError(); msg == "" || at.IsZero() {
		t.Error("last error")
	}
}

// The field numbers of api/ingress/v1/event.proto are the numbers that
// the code writes.
func TestSchemaFile(t *testing.T) {
	b, err := os.ReadFile("../../api/ingress/v1/event.proto")
	if err != nil {
		t.Fatal(err)
	}
	msg := regexp.MustCompile(`(?s)message IngressEvent \{(.*?)\n\}`).FindSubmatch(b)
	if msg == nil {
		t.Fatal("no IngressEvent message")
	}
	got := map[string]int{}
	for _, m := range regexp.MustCompile(`(\w+) = (\d+);`).FindAllSubmatch(msg[1], -1) {
		n, _ := strconv.Atoi(string(m[2]))
		got[string(m[1])] = n
	}
	want := map[string]int{
		"version": fVersion, "event_id": fID, "tenant_id": fTenant, "source_ingestor_id": fIngestor,
		"source_boot_id": fBoot, "request_id": fRequestID, "receive_time_unix_nano": fReceived, "signal": fSignal,
		"protocol": fProtocol, "transport": fTransport, "encoding": fEncoding, "receiver": fReceiver, "raw": fRaw,
		"otlp_payload": fCanonical, "items": fItems, "peer": fPeer, "user_agent": fUserAgent, "headers": fHeaders,
		"no_capture": fNoCapture, "self_telemetry": fSelfTelemetry, "kafka": fKafka, "arrow": fArrow,
		"raw_omitted": fRawOmitted, "raw_ref": fRawRef, "otlp_payload_ref": fCanonicalRef,
		"deliveries": fDelivery,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("schema fields %v\nwant %v", got, want)
	}
}

// A request that the client got an error for can still be committed: its
// items get a result that tells it. A Kafka record is tried again with the
// same id, and backpressure stores nothing.
func TestRefusedRequestHasAResult(t *testing.T) {
	to := &fakeAppender{got: map[int][]flow.Delivery{}}
	d := NewDeliveries(to, time.Hour)
	app := &fakeApp{err: ErrUncommitted}
	b := NewBoundary(app, false, time.Second)
	b.SetDeliveries(d)
	for _, ev := range []*Event{{ID: "late", Signal: model.Logs, Partition: 3}, {ID: "kafka", Kafka: &KafkaSource{}}} {
		if err := b.Admit(t.Context(), ev); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: %v", ev.ID, err)
		}
	}
	app.err = ErrUnavailable
	_ = b.Admit(t.Context(), &Event{ID: "full"})
	d.Close(t.Context())
	if len(to.got) != 1 || len(to.got[3]) != 1 {
		t.Fatalf("got %+v", to.got)
	}
	r := to.got[3][0]
	if r.EventID != "late" || r.Signal != model.Logs || r.Overall() != flow.StateError || r.Forwarded == nil ||
		*r.Forwarded != 0 || r.Results[0].Destination != RefusedBy {
		t.Errorf("got %+v", r)
	}
}

// The payload of a source that sent OTLP protobuf is in the event, and in
// the payload store, one time.
func TestOnePayload(t *testing.T) {
	data := bytes.Repeat([]byte("otlp"), 1000)
	ev := func() *Event {
		return &Event{
			Version: Version, ID: "e", Signal: model.Traces, Received: time.Unix(1700000000, 0),
			Raw: &Raw{Data: data, ContentType: "application/x-protobuf"}, Canonical: data,
		}
	}
	b, err := Encode(ev(), 5000, nil, "")
	if err != nil || bytes.Count(b, data) != 1 {
		t.Fatalf("%d copies, %v", bytes.Count(b, data), err)
	}
	got, err := Unmarshal(b)
	if err != nil || !got.rawIsCanonical() || !bytes.Equal(got.Canonical, data) ||
		got.Raw.ContentType != "application/x-protobuf" {
		t.Errorf("%v %+v", err, got)
	}
	if again := got.Marshal(); !bytes.Equal(again, b) {
		t.Error("a second encoding is different")
	}
	// Equal bytes of two payloads are two payloads.
	e := ev()
	e.Raw.Data = bytes.Clone(data)
	if b := e.Marshal(); bytes.Count(b, data) != 2 {
		t.Errorf("%d copies of two payloads", bytes.Count(b, data))
	}

	store := memPayloads{}
	if b, err = Encode(ev(), 1000, store, "s3"); err != nil || len(store) != 1 {
		t.Fatalf("%d objects, %v", len(store), err)
	}
	got, err = Unmarshal(b)
	if err != nil || got.RawRef == nil || got.CanonicalRef == nil || *got.RawRef != *got.CanonicalRef {
		t.Fatalf("%v %+v", err, got)
	}
	if err := Resolve(got, store); err != nil || !bytes.Equal(got.Canonical, data) {
		t.Errorf("resolve: %v", err)
	}
}

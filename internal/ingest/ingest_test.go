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

	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/protobuf/encoding/protowire"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/storage"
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
	if string(Key(&Event{ID: "i"})) != "i" || string(Key(&Event{Arrow: &ArrowSource{StreamID: "s"}})) != "s" ||
		string(Key(&Event{Kafka: &KafkaSource{Topic: "t", Partition: 2}})) != "t/2" {
		t.Error("partition keys")
	}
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
	store, err := storage.OpenArchive("file", t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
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

func TestWindow(t *testing.T) {
	w := newWindow(2)
	if w.add("a") || w.add("b") || !w.add("a") {
		t.Error("window")
	}
	w.add("c") // a goes
	if w.add("a") {
		t.Error("a was not forgotten")
	}
}

func TestArchiveFormat(t *testing.T) {
	ts := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	e1, e2 := &Event{Version: Version, ID: "1"}, &Event{Version: Version, ID: "2"}
	recs := []*kgo.Record{
		{Topic: "t", Partition: 0, Offset: 5, Value: e1.Marshal(), Timestamp: ts},
		{Topic: "u", Partition: 1, Offset: 7, Value: e2.Marshal(), Timestamp: ts},
		{Topic: "t", Partition: 0, Offset: 6, Value: e2.Marshal(), Timestamp: ts},
	}
	objs := ArchiveObjects(recs)
	if len(objs) != 2 || objs[0].Key != "v1/t/2026/12/21/0/00000000000000000005-00000000000000000006.events" {
		t.Fatalf("%+v", objs)
	}
	evs, err := ReadArchive(objs[0].Data)
	if err != nil || len(evs) != 2 || evs[0].ID != "1" || evs[1].ID != "2" {
		t.Errorf("%v %+v", err, evs)
	}
	if _, err := ReadArchive([]byte("nope")); err == nil {
		t.Error("bad magic read")
	}
	if _, err := ReadArchive(append([]byte(archiveMagic), 0xff)); err == nil {
		t.Error("bad length read")
	}
}

type fakePub struct{ got []*Event }

func (f *fakePub) Publish(_ context.Context, ev *Event) error { f.got = append(f.got, ev); return nil }
func (*fakePub) Close()                                       {}

func TestBoundary(t *testing.T) {
	var none *Boundary
	if none.Active() || none.KeepsRaw() {
		t.Error("nil boundary is active")
	}
	none.Close()
	id := storage.Identity{Tenant: "default", Part: storage.Part{Ingestor: "i", Boot: "b"}}
	pub := &fakePub{}
	b := NewBoundary(id, pub, false)
	ev := &Event{Raw: &Raw{Data: []byte("x")}}
	if err := b.Admit(t.Context(), ev); err != nil {
		t.Fatal(err)
	}
	if ev.Version != Version || ev.ID == "" || ev.RequestID != ev.ID || ev.Ingestor != "i" || ev.Raw != nil ||
		ev.RawOmitted != "disabled" || ev.Received.IsZero() {
		t.Errorf("%+v", ev)
	}
	if s := ev.Source(); s.EventID != ev.ID || s.Ingestor != "i" || s.Boot != "b" {
		t.Errorf("source %+v", s)
	}
}

func TestStats(t *testing.T) {
	c := &Counters{}
	if c.Role() != "standalone" {
		t.Error(c.Role())
	}
	c.SetRole("ingestor")
	ev := &Event{Protocol: ProtocolJaeger, Transport: TransportUDP}
	c.published(ev, 10)
	c.failed(ev, errors.New("down"))
	s := c.Status()
	if s.Role != "ingestor" || s.Published != 1 || s.PublishFailed != 1 || s.LastError != "down" ||
		s.ByProtocol["jaeger_udp"] != (LabelCounts{Published: 1, Failed: 1}) {
		t.Errorf("%+v", s)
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
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("schema fields %v\nwant %v", got, want)
	}
}

package e2e

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	arrowpb "github.com/open-telemetry/otel-arrow/go/api/experimental/arrow/v1"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/arrow"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpgrpc"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// The distributed ingestion path (docs/ingest.md): an ingestor publishes
// each request to an in-process Kafka, a worker consumes it and captures
// the items with the source identity of the ingestor.

const sourceTopic = "otlp_spans"

// broker is an in-process Kafka with the internal topics, the source
// topic, and a switch that fails every produce request.
type broker struct {
	c    *kfake.Cluster
	down atomic.Bool
}

func newBroker(t *testing.T) *broker {
	t.Helper()
	topics := make([]string, 0, 1+len(model.AllSignals))
	topics = append(topics, sourceTopic)
	for _, s := range model.AllSignals {
		topics = append(topics, config.DefaultIngestTopicPrefix+"."+string(s))
	}
	c, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, topics...))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	b := &broker{c: c}
	c.ControlKey(int16(kmsg.Produce), b.control)
	return b
}

// control answers NOT_ENOUGH_REPLICAS (retryable) to every produce
// request while the broker is down.
func (b *broker) control(req kmsg.Request) (kmsg.Response, error, bool) { //nolint:revive // the kfake control signature
	b.c.KeepControl()
	pr, ok := req.(*kmsg.ProduceRequest)
	if !b.down.Load() || !ok {
		return nil, nil, false //nolint:nilnil // not handled: kfake answers
	}
	resp, _ := pr.ResponseKind().(*kmsg.ProduceResponse)
	for _, t := range pr.Topics {
		rt := kmsg.NewProduceResponseTopic()
		rt.Topic, rt.TopicID = t.Topic, t.TopicID
		for _, p := range t.Partitions {
			rp := kmsg.NewProduceResponseTopicPartition()
			rp.Partition, rp.ErrorCode = p.Partition, kerr.NotEnoughReplicas.Code
			rt.Partitions = append(rt.Partitions, rp)
		}
		resp.Topics = append(resp.Topics, rt)
	}
	return resp, nil, true
}

func (b *broker) ingestConfig(t *testing.T, role string) config.Ingest {
	t.Helper()
	c := config.Default()
	c.Ingest = config.Ingest{Role: role, Kafka: &config.Kafka{Brokers: b.c.ListenAddrs()}, Timeout: config.Duration(time.Second)}
	if role == config.RoleWorker {
		c.Ingest.Archive = &config.IngestStore{Type: "file", Dir: t.TempDir()}
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	return c.Ingest
}

// ingestor is a proxy in the ingestor role, with every receiver.
type ingestor struct {
	p    *pipeline.Pipeline
	recv *receiver.Receivers
	addr map[string]string
}

var ingestorID = storage.Identity{Tenant: storage.DefaultTenant, Part: storage.Part{Ingestor: "ing-a", Boot: "boot-1"}}

func startIngestor(t *testing.T, b *broker) *ingestor {
	t.Helper()
	return startIngestorWith(t, b, nil, nil)
}

// startIngestorWith changes the config with mut and uses the payload
// store payloads.
func startIngestorWith(t *testing.T, b *broker, mut func(*config.Ingest), payloads ingest.Payloads) *ingestor {
	t.Helper()
	cfg := b.ingestConfig(t, config.RoleIngestor)
	if mut != nil {
		mut(&cfg)
	}
	pub, err := ingest.NewKafkaPublisher(cfg, payloads)
	if err != nil {
		t.Fatal(err)
	}
	fwd, err := forwarder.NewManager("async", nil)
	if err != nil {
		t.Fatal(err)
	}
	reg := stats.NewRegistry()
	p := pipeline.New(reg, capture.NewManager(100, ""), fwd, 100, 1)
	r := receiver.New(p)
	bd := ingest.NewBoundary(ingestorID, pub, true)
	r.SetBoundary(bd)
	in := &ingestor{p: p, recv: r, addr: map[string]string{}}
	for _, k := range receiver.Kinds {
		if err := r.Apply(k, config.Listener{Listen: "127.0.0.1:0"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range r.Status() {
		in.addr[s.Kind] = s.Address
	}
	t.Cleanup(func() {
		r.Close(context.Background())
		bd.Close()
		p.Close()
		fwd.Close()
	})
	return in
}

// worker is a proxy in the worker role; it records each event too.
type worker struct {
	p      *pipeline.Pipeline
	w      *ingest.Worker
	mu     sync.Mutex
	events []*ingest.Event
}

// startWorker starts a worker; archive nil uses a new folder.
func startWorker(t *testing.T, b *broker, archive ingest.Archive) *worker {
	t.Helper()
	return startWorkerWith(t, b, archive, nil)
}

func startWorkerWith(t *testing.T, b *broker, archive ingest.Archive, payloads ingest.Payloads) *worker {
	t.Helper()
	if archive == nil {
		ar, err := storage.OpenArchive("file", t.TempDir(), nil)
		if err != nil {
			t.Fatal(err)
		}
		archive = ar
	}
	fwd, err := forwarder.NewManager("async", nil)
	if err != nil {
		t.Fatal(err)
	}
	caps := capture.NewManager(100, "")
	caps.SetIdentity(storage.Identity{Tenant: storage.DefaultTenant, Part: storage.Part{Ingestor: "work-b", Boot: "boot-9"}})
	wk := &worker{p: pipeline.New(stats.NewRegistry(), caps, fwd, 100, 1)}
	cfg := b.ingestConfig(t, config.RoleWorker)
	wk.w, err = ingest.NewWorker(cfg, func(ev *ingest.Event) error {
		wk.mu.Lock()
		wk.events = append(wk.events, ev)
		wk.mu.Unlock()
		return wk.p.HandleEvent(ev)
	}, archive, payloads)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		wk.w.Close()
		wk.p.Close()
		fwd.Close()
	})
	return wk
}

func (w *worker) all() []*ingest.Event {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]*ingest.Event(nil), w.events...)
}

// event waits for the first event with the protocol and encoding.
func (w *worker) event(t *testing.T, protocol, encoding string) *ingest.Event {
	t.Helper()
	var got *ingest.Event
	eventuallyWithin(t, kafkaWait, "event "+protocol+"/"+encoding, func() bool {
		for _, ev := range w.all() {
			if ev.Protocol == protocol && ev.Encoding == encoding {
				got = ev
				return true
			}
		}
		return false
	})
	return got
}

// checkCaptured checks that the worker captured the event's items with
// the ingestor as their source and the worker as their storage writer.
func (w *worker) checkCaptured(t *testing.T, ev *ingest.Event) {
	t.Helper()
	var rec *capture.Record
	eventually(t, "captured item of "+ev.ID, func() bool {
		for _, r := range tailOf(t, w.p.Captures, ev.Signal).Find(capture.Query{Limit: 1000}).Items {
			if r.Request != nil && r.Request.Source != nil && r.Request.Source.EventID == ev.ID {
				rec = r
				return true
			}
		}
		return false
	})
	src := rec.Request.Source
	if src.Ingestor != "ing-a" || src.Boot != "boot-1" || src.Tenant != "default" || src.Protocol != ev.Protocol ||
		src.Encoding != ev.Encoding {
		t.Errorf("source %+v", src)
	}
	if o := rec.Origin(); o == nil || o.Ingestor != "work-b" {
		t.Errorf("storage writer %+v, want work-b", o)
	}
	// The JSON of the item (API, capture store) has both identities.
	var js struct {
		Ingestor string `json:"ingestor_id"`
		Request  struct {
			Source struct {
				Ingestor string `json:"ingestor_id"`
				EventID  string `json:"event_id"`
			} `json:"source"`
		} `json:"request"`
	}
	b, err := json.Marshal(rec)
	if err != nil || json.Unmarshal(b, &js) != nil || js.Ingestor != "work-b" ||
		js.Request.Source.Ingestor != "ing-a" || js.Request.Source.EventID != ev.ID {
		t.Errorf("item JSON %s: %v", b, err)
	}
	if !rec.Request.Received.Equal(ev.Received) || rec.Request.Transport != ev.Receiver {
		t.Errorf("request %+v, event received %v receiver %s", rec.Request, ev.Received, ev.Receiver)
	}
}

// checkCanonical checks that the canonical data is the OTLP request want.
func checkCanonical(t *testing.T, ev *ingest.Event, want proto.Message) {
	t.Helper()
	got := model.NewRequest(ev.Signal)
	if err := proto.Unmarshal(ev.Canonical, got); err != nil || !proto.Equal(got, want) {
		t.Errorf("canonical %v (%v), want %v", got, err, want)
	}
}

func checkRaw(t *testing.T, ev *ingest.Event, boundary string, data []byte) {
	t.Helper()
	if ev.Raw == nil || ev.Raw.Boundary != boundary || (data != nil && !bytes.Equal(ev.Raw.Data, data)) {
		t.Errorf("raw %+v, want boundary %s and %d bytes", ev.Raw, boundary, len(data))
	}
}

// Every OTLP variant goes through the internal Kafka to the worker.
func TestIngestOTLP(t *testing.T) {
	b := newBroker(t)
	in := startIngestor(t, b)
	wk := startWorker(t, b, nil)
	want := sampleTraces()

	if _, err := exportTraces(t, in.addr[receiver.GRPC], want, "x-tenant", "acme"); err != nil {
		t.Fatal(err)
	}
	pb, _ := proto.Marshal(want)
	ev := wk.event(t, ingest.ProtocolOTLP, ingest.EncodingProtobuf)
	if ev.Transport != ingest.TransportGRPC || ev.Receiver != "grpc" || ev.Headers["x-tenant"] != "acme" || ev.Items != 2 {
		t.Errorf("grpc event %+v", ev)
	}
	checkRaw(t, ev, ingest.BoundaryGRPCMessage, pb)
	checkCanonical(t, ev, want)
	wk.checkCaptured(t, ev)

	base := "http://" + in.addr[receiver.HTTP]
	if code := post(t, base+"/v1/traces", "application/x-protobuf", pb); code != http.StatusOK {
		t.Fatalf("http/protobuf: %d", code)
	}
	js, _ := otlpjson.Marshal(want)
	if code := post(t, base+"/v1/traces", "application/json", js); code != http.StatusOK {
		t.Fatalf("http/json: %d", code)
	}
	var evPB *ingest.Event
	eventuallyWithin(t, kafkaWait, "http/protobuf event", func() bool {
		for _, e := range wk.all() {
			if e.Transport == ingest.TransportHTTP && e.Encoding == ingest.EncodingProtobuf {
				evPB = e
				return true
			}
		}
		return false
	})
	checkRaw(t, evPB, ingest.BoundaryHTTPBody, pb)
	if evPB.Raw.ContentType != "application/x-protobuf" || evPB.Receiver != "http/protobuf" {
		t.Errorf("http/protobuf raw %+v receiver %s", evPB.Raw, evPB.Receiver)
	}
	checkCanonical(t, evPB, want)
	wk.checkCaptured(t, evPB)
	evJS := wk.event(t, ingest.ProtocolOTLP, ingest.EncodingJSON)
	checkRaw(t, evJS, ingest.BoundaryHTTPBody, js) // the original JSON, not the protobuf
	checkCanonical(t, evJS, want)
	wk.checkCaptured(t, evJS)
	if in.p.Stats.Get(model.Traces).Summary().Items != 6 {
		t.Errorf("the ingestor still inspects: %+v", in.p.Stats.Get(model.Traces).Summary())
	}
}

// An Arrow stream: each batch is one event with the batch as it arrived
// (before its decode), the stream id and the batch sequence.
func TestIngestArrow(t *testing.T) {
	b := newBroker(t)
	in := startIngestor(t, b)
	wk := startWorker(t, b, nil)
	conn, err := grpc.NewClient(in.addr[receiver.Arrow], grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	exp := arrow.NewExporter(conn, "ingest-test", nil)
	defer exp.Close()
	want := sampleTraces()
	pb, _ := proto.Marshal(want)
	for range 2 { // the second batch uses the dictionaries of the first
		if err := exp.Send(t.Context(), model.Traces, pb, map[string][]string{"tenant": {"a"}}); err != nil {
			t.Fatal(err)
		}
	}
	var evs []*ingest.Event
	eventuallyWithin(t, kafkaWait, "two arrow events", func() bool {
		evs = nil
		for _, e := range wk.all() {
			if e.Protocol == ingest.ProtocolArrow {
				evs = append(evs, e)
			}
		}
		return len(evs) == 2
	})
	for i, ev := range evs {
		a := ev.Arrow
		if a == nil || a.StreamID != evs[0].Arrow.StreamID || a.Seq != uint64(i+1) || a.Requests != 1 ||
			ev.Encoding != ingest.EncodingArrow || ev.Headers["tenant"] != "a" {
			t.Fatalf("event %d: %+v arrow %+v", i, ev, a)
		}
		checkRaw(t, ev, ingest.BoundaryArrowBatch, nil)
		var bar arrowpb.BatchArrowRecords
		if err := proto.Unmarshal(ev.Raw.Data, &bar); err != nil || bar.GetBatchId() != a.BatchID ||
			len(bar.GetArrowPayloads()) == 0 {
			t.Errorf("raw of batch %d is not the BatchArrowRecords message: %v", i, err)
		}
		if bytes.Equal(ev.Raw.Data, ev.Canonical) {
			t.Error("raw is the decoded OTLP")
		}
		// The Arrow round trip can add empty fields: compare the spans.
		got := model.NewRequest(model.Traces)
		if err := proto.Unmarshal(ev.Canonical, got); err != nil || model.CountItems(got) != 2 {
			t.Errorf("canonical of batch %d: %v, %d spans", i, err, model.CountItems(got))
		}
		wk.checkCaptured(t, ev)
	}
}

// The bridges (Zipkin, Jaeger HTTP, gRPC and UDP, remote write) use the
// same boundary.
func TestIngestBridges(t *testing.T) {
	b := newBroker(t)
	in := startIngestor(t, b)
	wk := startWorker(t, b, nil)
	base := "http://" + in.addr[receiver.HTTP]
	zipkin := []byte(`[{"traceId":"463ac35c9f6413ad48485a3953bb6124","id":"a2fb4a1d1a96d312","name":"get",` +
		`"timestamp":1700000000000000,"duration":10,"localEndpoint":{"serviceName":"web"}}]`)
	if code := post(t, base+"/api/v2/spans", "application/json", zipkin); code != http.StatusAccepted {
		t.Fatalf("zipkin: %d", code)
	}
	if code := post(t, base+"/api/traces", "application/x-thrift", jaegerThriftBatch()); code != http.StatusAccepted {
		t.Fatalf("jaeger http: %d", code)
	}
	rw := sampleRemoteWrite()
	if code := post(t, base+"/api/v1/write", "application/x-protobuf", rw); code != http.StatusNoContent {
		t.Fatalf("remote write: %d", code)
	}
	postJaegerGRPC(t, in.addr[receiver.GRPC])
	c, err := net.Dial("udp", in.addr[receiver.JaegerBinary])
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	udp := jaegerUDPBinary()
	if _, err := c.Write(udp); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		protocol, encoding, transport, boundary string
		raw                                     []byte
	}{
		{ingest.ProtocolZipkin, ingest.EncodingJSON, ingest.TransportHTTP, ingest.BoundaryHTTPBody, zipkin},
		{ingest.ProtocolJaeger, ingest.EncodingThriftBinary, ingest.TransportHTTP, ingest.BoundaryHTTPBody, nil},
		{ingest.ProtocolPrometheus, ingest.EncodingRemoteWriteV1, ingest.TransportHTTP, ingest.BoundaryHTTPBody, rw},
		{ingest.ProtocolJaeger, ingest.EncodingProtobuf, ingest.TransportGRPC, ingest.BoundaryGRPCMessage, nil},
		{ingest.ProtocolJaeger, ingest.EncodingThriftBinary, ingest.TransportUDP, ingest.BoundaryUDPDatagram, udp},
	}
	for _, tc := range cases {
		var ev *ingest.Event
		eventuallyWithin(t, kafkaWait, tc.protocol+" "+tc.transport, func() bool {
			for _, e := range wk.all() {
				if e.Protocol == tc.protocol && e.Encoding == tc.encoding && e.Transport == tc.transport {
					ev = e
					return true
				}
			}
			return false
		})
		checkRaw(t, ev, tc.boundary, tc.raw)
		if len(ev.Canonical) == 0 || ev.Items == 0 {
			t.Errorf("%s: no canonical OTLP (%d items)", tc.protocol, ev.Items)
		}
		wk.checkCaptured(t, ev)
	}
}

// A Kafka source record keeps its position, key and headers; its offset
// is committed only after the event is in the internal Kafka.
func TestIngestKafkaSource(t *testing.T) {
	b := newBroker(t)
	in := startIngestor(t, b)
	wk := startWorker(t, b, nil)
	pb, _ := proto.Marshal(sampleTraces())
	produceSource(t, b, &kgo.Record{
		Topic: sourceTopic, Key: []byte("k1"), Value: pb,
		Headers: []kgo.RecordHeader{{Key: "x-src", Value: []byte("v")}},
	})
	rc := kafkaSource(t, b)
	if err := in.recv.ApplyKafka(rc); err != nil {
		t.Fatal(err)
	}
	ev := wk.event(t, ingest.ProtocolKafka, ingest.EncodingProtobuf)
	k := ev.Kafka
	if k == nil || k.Topic != sourceTopic || k.Offset != 0 || string(k.Key) != "k1" || len(k.Headers) != 1 ||
		k.Group != rc.GroupID || k.Cluster == "" || ev.ID != ingest.KafkaID(k.Cluster, sourceTopic, 0, 0) {
		t.Fatalf("kafka source %+v, id %s", k, ev.ID)
	}
	checkRaw(t, ev, ingest.BoundaryKafkaValue, pb)
	wk.checkCaptured(t, ev)
	commits := ingest.Stats.SourceCommits.Load()
	eventually(t, "source offset committed", func() bool { return committed(t, b, rc.GroupID) == 1 })

	// The broker fails: the record is not committed and is published
	// again until it works.
	if err := in.recv.ApplyKafka(nil); err != nil {
		t.Fatal(err)
	}
	produceSource(t, b, &kgo.Record{Topic: sourceTopic, Value: pb})
	failed := ingest.Stats.PublishFailed.Load()
	b.down.Store(true)
	if err := in.recv.ApplyKafka(rc); err != nil {
		t.Fatal(err)
	}
	eventuallyWithin(t, kafkaWait, "publish retries", func() bool { return ingest.Stats.PublishFailed.Load() >= failed+2 })
	if got := committed(t, b, rc.GroupID); got != 1 {
		t.Errorf("committed %d while the broker is down, want 1", got)
	}
	// A restart while the record is not published gives the record again.
	if err := in.recv.ApplyKafka(nil); err != nil {
		t.Fatal(err)
	}
	b.down.Store(false)
	if err := in.recv.ApplyKafka(rc); err != nil {
		t.Fatal(err)
	}
	eventuallyWithin(t, kafkaWait, "second record after the restart", func() bool { return committed(t, b, rc.GroupID) == 2 })
	if ingest.Stats.SourceCommits.Load() <= commits {
		t.Error("no source commit counted")
	}
	second := ingest.KafkaID(ev.Kafka.Cluster, sourceTopic, 0, 1)
	eventuallyWithin(t, kafkaWait, "second event", func() bool {
		for _, e := range wk.all() {
			if e.ID == second {
				return true
			}
		}
		return false
	})
}

// The same event published twice reaches the worker's pipeline once.
func TestIngestDuplicates(t *testing.T) {
	b := newBroker(t)
	wk := startWorker(t, b, nil)
	pub, err := ingest.NewKafkaPublisher(b.ingestConfig(t, config.RoleIngestor), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pub.Close()
	bd := ingest.NewBoundary(ingestorID, pub, true)
	pb, _ := proto.Marshal(sampleTraces())
	dups := ingest.Stats.Duplicates.Load()
	for range 2 {
		ev := &ingest.Event{ID: "dup-1", Signal: model.Traces, Protocol: ingest.ProtocolOTLP, Canonical: pb, Receiver: "grpc"}
		if err := bd.Admit(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
	}
	eventuallyWithin(t, kafkaWait, "duplicate dropped", func() bool { return ingest.Stats.Duplicates.Load() == dups+1 })
	if n := len(wk.all()); n != 1 {
		t.Errorf("handled %d events, want 1", n)
	}
	if got := tailOf(t, wk.p.Captures, model.Traces).Find(capture.Query{Limit: 100}).Items; len(got) != 2 {
		t.Errorf("captured %d spans, want 2", len(got))
	}
}

// While the internal Kafka fails, OTLP and Arrow clients get a retryable
// error, never an OK; they succeed again when it is back.
func TestIngestBrokerFailure(t *testing.T) {
	b := newBroker(t)
	in := startIngestor(t, b)
	b.down.Store(true)
	_, err := exportTraces(t, in.addr[receiver.GRPC], sampleTraces())
	if status.Code(err) != codes.Unavailable {
		t.Errorf("grpc: %v, want Unavailable", err)
	}
	pb, _ := proto.Marshal(sampleTraces())
	res, err := http.Post("http://"+in.addr[receiver.HTTP]+"/v1/traces", "application/x-protobuf", bytes.NewReader(pb))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusServiceUnavailable || res.Header.Get("Retry-After") == "" {
		t.Errorf("http: %d %v, want 503 with Retry-After", res.StatusCode, res.Header)
	}
	conn, err := grpc.NewClient(in.addr[receiver.Arrow], grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	exp := arrow.NewExporter(conn, "fail-test", nil)
	defer exp.Close()
	if err := exp.Send(t.Context(), model.Traces, pb, nil); status.Code(err) != codes.Unavailable {
		t.Errorf("arrow: %v, want Unavailable", err)
	}
	if got := in.p.Stats.Get(model.Traces).Summary(); got.Items != 0 || got.RejectedBy[stats.ReasonIngest] < 3 {
		t.Errorf("not accepted requests reached the pipeline: %+v", got)
	}
	// Back up: a client retry gets OK (the producer can still be in its
	// retry backoff for the first one).
	b.down.Store(false)
	eventuallyWithin(t, kafkaWait, "grpc after recovery", func() bool {
		_, err := exportTraces(t, in.addr[receiver.GRPC], sampleTraces())
		return err == nil
	})
	eventuallyWithin(t, kafkaWait, "arrow after recovery", func() bool {
		return exp.Send(t.Context(), model.Traces, pb, nil) == nil
	})
	if got := in.p.Stats.Get(model.Traces).Summary().Items; got < 4 {
		t.Errorf("accepted %d spans after recovery", got)
	}
}

// The worker archives each fetch before it commits; the archive keeps the
// events as they were published.
func TestIngestArchive(t *testing.T) {
	b := newBroker(t)
	in := startIngestor(t, b)
	ar, err := storage.OpenArchive("file", t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	wk := startWorker(t, b, ar)
	if _, err := exportTraces(t, in.addr[receiver.GRPC], sampleTraces()); err != nil {
		t.Fatal(err)
	}
	ev := wk.event(t, ingest.ProtocolOTLP, ingest.EncodingProtobuf)
	var objs []storage.ArchiveObject
	eventuallyWithin(t, kafkaWait, "archive object", func() bool {
		objs, _ = ar.List("")
		return len(objs) == 1
	})
	data, err := ar.Get(objs[0].Key, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	evs, err := ingest.ReadArchive(data)
	if err != nil || len(evs) != 1 || evs[0].ID != ev.ID || !bytes.Equal(evs[0].Raw.Data, ev.Raw.Data) {
		t.Fatalf("archive %v: %+v", err, evs)
	}
}

func kafkaSource(t *testing.T, b *broker) *config.KafkaReceiver {
	t.Helper()
	rc := &config.KafkaReceiver{
		Kafka:         config.Kafka{Brokers: b.c.ListenAddrs(), Topics: config.KafkaTopics{Traces: sourceTopic}},
		InitialOffset: "earliest",
	}
	if err := (&config.Config{Receivers: config.Receivers{Kafka: rc}}).Validate(); err != nil {
		t.Fatal(err)
	}
	return rc
}

func produceSource(t *testing.T, b *broker, rec *kgo.Record) {
	t.Helper()
	cl, err := kgo.NewClient(kgo.SeedBrokers(b.c.ListenAddrs()...))
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if err := cl.ProduceSync(t.Context(), rec).FirstErr(); err != nil {
		t.Fatal(err)
	}
}

// committed is the next offset that the group committed for partition 0
// of the source topic (0: none).
func committed(t *testing.T, b *broker, group string) int64 {
	t.Helper()
	cl, err := kgo.NewClient(kgo.SeedBrokers(b.c.ListenAddrs()...))
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	req := kmsg.NewPtrOffsetFetchRequest()
	req.Group = group
	rt := kmsg.NewOffsetFetchRequestTopic()
	rt.Topic, rt.Partitions = sourceTopic, []int32{0}
	req.Topics = append(req.Topics, rt)
	resp, err := req.RequestWith(t.Context(), cl)
	if err != nil || len(resp.Topics) == 0 || len(resp.Topics[0].Partitions) == 0 {
		return 0
	}
	return max(resp.Topics[0].Partitions[0].Offset, 0)
}

// jaegerThriftBatch is a jaeger.Batch (process "svc", one span "op") in
// binary Thrift, as the Jaeger HTTP collector API takes it.
func jaegerThriftBatch() []byte {
	be := binary.BigEndian
	str := func(b []byte, s string) []byte { return append(be.AppendUint32(b, uint32(len(s))), s...) }
	field := func(b []byte, typ byte, id uint16) []byte { return be.AppendUint16(append(b, typ), id) }
	d := append(str(field(field(nil, 12, 1), 11, 1), "svc"), 0) // process
	d = be.AppendUint32(append(field(d, 15, 2), 12), 1)         // spans: 1 struct
	d = be.AppendUint64(field(d, 10, 1), 1)
	d = be.AppendUint64(field(d, 10, 3), 2)
	return append(str(field(d, 11, 5), "op"), 0, 0) // end span, batch
}

// jaegerUDPBinary is emitBatch(jaegerThriftBatch) in strict binary Thrift.
func jaegerUDPBinary() []byte {
	be := binary.BigEndian
	d := be.AppendUint32(nil, 0x80010004)
	d = append(be.AppendUint32(d, 9), "emitBatch"...)
	d = be.AppendUint32(d, 1)
	d = be.AppendUint16(append(d, 12), 1) // args.batch
	return append(append(d, jaegerThriftBatch()...), 0)
}

func postJaegerGRPC(t *testing.T, addr string) {
	t.Helper()
	span := pbBytes(nil, 1, make([]byte, 16))
	span = pbBytes(span, 2, []byte{0, 0, 0, 0, 0, 0, 0, 1})
	span = pbBytes(span, 3, []byte("GET /"))
	batch := pbBytes(pbBytes(nil, 1, span), 2, pbBytes(nil, 1, []byte("web")))
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := conn.Invoke(ctx, "/jaeger.api_v2.CollectorService/PostSpans",
		&otlpgrpc.Frame{Data: pbBytes(nil, 1, batch)}, &otlpgrpc.Frame{}, grpc.ForceCodec(otlpgrpc.Codec{})); err != nil {
		t.Fatalf("PostSpans: %v", err)
	}
}

// An event over max_event_size goes to Kafka with references to the
// payload store; without a store the request is refused, not dropped.
func TestIngestOversize(t *testing.T) {
	b := newBroker(t)
	small := func(c *config.Ingest) { c.MaxEventSize = 3000 }
	refused := startIngestorWith(t, b, small, nil)
	big := sampleTraces()
	ss := big.ResourceSpans[0].ScopeSpans[0]
	for range 6 { // about 5 KB
		ss.Spans = append(ss.Spans, ss.Spans...)
	}
	pb, _ := proto.Marshal(big)
	if _, err := exportTraces(t, refused.addr[receiver.GRPC], big); status.Code(err) != codes.InvalidArgument {
		t.Errorf("grpc without a payload store: %v, want InvalidArgument", err)
	}
	if code := post(t, "http://"+refused.addr[receiver.HTTP]+"/v1/traces", "application/x-protobuf", pb); code !=
		http.StatusRequestEntityTooLarge {
		t.Errorf("http without a payload store: %d, want 413", code)
	}

	store, err := storage.OpenArchive("file", t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	in := startIngestorWith(t, b, func(c *config.Ingest) {
		small(c)
		c.PayloadStore = &config.IngestStore{Type: "file", Dir: "x"}
	}, store)
	wk := startWorkerWith(t, b, nil, store)
	if _, err := exportTraces(t, in.addr[receiver.GRPC], big); err != nil {
		t.Fatal(err)
	}
	ev := wk.event(t, ingest.ProtocolOTLP, ingest.EncodingProtobuf)
	if ev.RawRef == nil || ev.RawRef.Store != "file" || len(ev.Raw.Data) != 0 || ev.CanonicalRef == nil {
		t.Fatalf("refs %+v %+v", ev.RawRef, ev.CanonicalRef)
	}
	raw, err := store.Get(ev.RawRef.Key, 1<<20)
	if err != nil || !bytes.Equal(raw, pb) {
		t.Errorf("raw payload in the store: %v", err)
	}
	checkCanonical(t, ev, big) // read back from the store
	wk.checkCaptured(t, ev)
}

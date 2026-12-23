package e2e

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	arrowpb "github.com/open-telemetry/otel-arrow/go/api/experimental/arrow/v1"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/arrow"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/compression"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
	"github.com/eenchev/otel-swissknife/internal/otlpgrpc"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// The distributed ingestion path (docs/ingest.md): an ingestor writes
// each request to the ingress archive in the shared storage before it
// accepts the request. A reader (as an analyzer does) reads the events
// back and captures the items with the source identity of the ingestor.

const sourceTopic = "otlp_spans"

// broker is an in-process Kafka with the source topic.
type broker struct{ c *kfake.Cluster }

func newBroker(t *testing.T) *broker {
	t.Helper()
	c, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, sourceTopic))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return &broker{c: c}
}

// shared is the shared storage of a test: a folder, with switchable
// faults.
type shared struct {
	st *objstoretest.Faulty
	ar *archive.Archive
}

func newShared(t *testing.T) *shared {
	t.Helper()
	return newSharedWith(t, t.TempDir(), nil)
}

// newSharedWith uses the folder dir; c encrypts the objects (nil: none).
func newSharedWith(t *testing.T, dir string, c *storage.Cipher) *shared {
	t.Helper()
	f, err := objstore.NewFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	var inner objstore.Store = f
	if c != nil {
		inner = objstore.Seal(f, c)
	}
	st := &objstoretest.Faulty{Store: inner}
	ar, err := archive.Open(t.Context(), st, storage.DefaultTenant, 4)
	if err != nil {
		t.Fatal(err)
	}
	return &shared{st: st, ar: ar}
}

// down makes every write of the shared storage fail (or work again).
func (s *shared) down(on bool) {
	if !on {
		s.st.SetFail(nil)
		return
	}
	s.st.SetFail(func(op, _ string) error {
		if op == "get" || op == "head" || op == "list" {
			return nil
		}
		return objstoretest.ErrInjected
	})
}

// ingestor is a proxy in the ingestor role, with every receiver.
type ingestor struct {
	p    *pipeline.Pipeline
	recv *receiver.Receivers
	addr map[string]string
}

func ingestConfig(t *testing.T) config.Ingest {
	t.Helper()
	c := config.DefaultFor(config.RoleIngestor)
	c.SharedStorage = &config.SharedStorage{Type: "file", Dir: "unused"}
	c.Ingest.Timeout = config.Duration(time.Second)
	c.Ingest.Segment.MaxAge = config.Duration(10 * time.Millisecond)
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	return c.Ingest
}

func startIngestor(t *testing.T, sh *shared) *ingestor {
	t.Helper()
	return startIngestorWith(t, sh, nil)
}

// startIngestorWith changes the config with mut.
func startIngestorWith(t *testing.T, sh *shared, mut func(*config.Ingest)) *ingestor {
	t.Helper()
	return startIngestorAs(t, sh, "ing-a", mut)
}

// startIngestorAs starts an ingestor with the instance id id, which
// forwards to dests.
func startIngestorAs(t *testing.T, sh *shared, id string, mut func(*config.Ingest), dests ...config.Destination) *ingestor {
	t.Helper()
	cfg := ingestConfig(t)
	if mut != nil {
		mut(&cfg)
	}
	w, err := sh.ar.NewWriter(archive.Instance{ID: id, Boot: "boot-1"}, archive.WriterConfig{
		MaxSegmentAge: cfg.Segment.MaxAge.D(), MaxEventBytes: int(cfg.MaxEventSize), RetryMax: 100 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	fwd, err := forwarder.NewManager("primary", dests)
	if err != nil {
		t.Fatal(err)
	}
	reg := stats.NewRegistry()
	fwd.SetStats(reg)
	p := pipeline.New(reg, capture.NewManager(100, ""), fwd, 100, 1)
	r := receiver.New(p)
	b := ingest.NewBoundary(w, cfg.RawOn(), cfg.Timeout.D())
	r.SetBoundary(b)
	p.SetBoundary(b, int64(cfg.MaxPending)/4)
	ds := ingest.NewDeliveries(w, 20*time.Millisecond)
	p.SetDeliveries(ds)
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
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		p.Close()
		fwd.Close()
		ds.Close(ctx)
		w.Close(ctx)
	})
	return in
}

// reader reads the committed events of the archive, as an analyzer
// does, and gives them to its own pipeline.
type reader struct {
	ar     *archive.Archive
	p      *pipeline.Pipeline
	mu     sync.Mutex
	next   map[string]uint64
	events []*ingest.Event
}

func startReader(t *testing.T, sh *shared) *reader {
	t.Helper()
	fwd, err := forwarder.NewManager("async", nil)
	if err != nil {
		t.Fatal(err)
	}
	caps := capture.NewManager(100, "")
	caps.SetIdentity(storage.Identity{Tenant: storage.DefaultTenant, Part: storage.Part{Ingestor: "work-b", Boot: "boot-9"}})
	r := &reader{ar: sh.ar, p: pipeline.New(stats.NewRegistry(), caps, fwd, 100, 1), next: map[string]uint64{}}
	t.Cleanup(func() {
		r.p.Close()
		fwd.Close()
	})
	return r
}

// poll reads the segments that are new since the last poll.
func (r *reader) poll(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	for p := range r.ar.Partitions() {
		streams, err := r.ar.Streams(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range streams {
			r.pollStream(t, p, s)
		}
	}
}

func (r *reader) pollStream(t *testing.T, p int, s archive.Stream) {
	t.Helper()
	key := fmt.Sprint(s, "/", p)
	ms, err := r.ar.Committed(t.Context(), p, s, r.next[key], 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		evs, err := r.ar.Read(t.Context(), m)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range evs {
			if len(ev.Deliveries) > 0 {
				r.p.Captures.Deliver(ev.Deliveries, func(string) bool { return true })
				continue
			}
			if err := r.ar.Resolve(ev); err != nil {
				t.Fatal(err)
			}
			if err := r.p.HandleEvent(ev, pipeline.EventOptions{}); err != nil {
				t.Fatal(err)
			}
			r.mu.Lock()
			r.events = append(r.events, ev)
			r.mu.Unlock()
		}
		r.next[key] = m.Last
	}
}

func (r *reader) all(t *testing.T) []*ingest.Event {
	t.Helper()
	r.poll(t)
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.events)
}

// event waits for the first event with the protocol and encoding.
func (r *reader) event(t *testing.T, protocol, encoding string) *ingest.Event {
	t.Helper()
	return r.find(t, protocol+"/"+encoding, func(ev *ingest.Event) bool {
		return ev.Protocol == protocol && ev.Encoding == encoding
	})
}

// find waits for the first event that ok accepts.
func (r *reader) find(t *testing.T, what string, ok func(*ingest.Event) bool) *ingest.Event {
	t.Helper()
	var got *ingest.Event
	eventually(t, "event "+what, func() bool {
		i := slices.IndexFunc(r.all(t), ok)
		if i >= 0 {
			got = r.events[i]
		}
		return i >= 0
	})
	return got
}

// checkCaptured checks that the reader captured the event's items with
// the ingestor as their source and the reader as their storage writer.
func (r *reader) checkCaptured(t *testing.T, ev *ingest.Event) {
	t.Helper()
	var rec *capture.Record
	eventually(t, "captured item of "+ev.ID, func() bool {
		for _, x := range tailOf(t, r.p.Captures, ev.Signal).Find(capture.Query{Limit: 1000}).Items {
			if x.Request != nil && x.Request.Source != nil && x.Request.Source.EventID == ev.ID {
				rec = x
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
		StoredBy struct {
			Instance string `json:"instance_id"`
		} `json:"stored_by"`
		Request struct {
			Source struct {
				Ingestor string `json:"ingestor_id"`
				EventID  string `json:"event_id"`
			} `json:"source"`
		} `json:"request"`
	}
	b, err := json.Marshal(rec)
	if err != nil || json.Unmarshal(b, &js) != nil || js.StoredBy.Instance != "work-b" ||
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

// Every OTLP variant goes through the archive to the reader.
func TestIngestOTLP(t *testing.T) {
	sh := newShared(t)
	in := startIngestor(t, sh)
	wk := startReader(t, sh)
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
	evPB := wk.find(t, "http/protobuf", func(e *ingest.Event) bool {
		return e.Transport == ingest.TransportHTTP && e.Encoding == ingest.EncodingProtobuf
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
	sh := newShared(t)
	in := startIngestor(t, sh)
	wk := startReader(t, sh)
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
	eventually(t, "two arrow events", func() bool {
		evs = nil
		for _, e := range wk.all(t) {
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
	sh := newShared(t)
	in := startIngestor(t, sh)
	wk := startReader(t, sh)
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
		ev := wk.find(t, tc.protocol+" "+tc.transport, func(e *ingest.Event) bool {
			return e.Protocol == tc.protocol && e.Encoding == tc.encoding && e.Transport == tc.transport
		})
		checkRaw(t, ev, tc.boundary, tc.raw)
		if len(ev.Canonical) == 0 || ev.Items == 0 {
			t.Errorf("%s: no canonical OTLP (%d items)", tc.protocol, ev.Items)
		}
		wk.checkCaptured(t, ev)
	}
}

// A Kafka source record keeps its position, key and headers; its offset
// is committed only after the event is committed in the archive.
func TestIngestKafkaSource(t *testing.T) {
	b, sh := newBroker(t), newShared(t)
	in := startIngestor(t, sh)
	wk := startReader(t, sh)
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
	eventuallyWithin(t, kafkaWait, "source offset committed", func() bool { return committed(t, b, rc.GroupID) == 1 })

	// The storage fails: the record is not committed and is written
	// again until it works.
	if err := in.recv.ApplyKafka(nil); err != nil {
		t.Fatal(err)
	}
	produceSource(t, b, &kgo.Record{Topic: sourceTopic, Value: pb})
	failed := failures()
	sh.down(true)
	if err := in.recv.ApplyKafka(rc); err != nil {
		t.Fatal(err)
	}
	eventuallyWithin(t, kafkaWait, "write retries", func() bool { return failures() >= failed+2 })
	if got := committed(t, b, rc.GroupID); got != 1 {
		t.Errorf("committed %d while the storage is down, want 1", got)
	}
	sh.down(false)
	eventuallyWithin(t, kafkaWait, "second record committed", func() bool { return committed(t, b, rc.GroupID) == 2 })
	if ingest.Stats.SourceCommits.Load() <= commits {
		t.Error("no source commit counted")
	}
	second := ingest.KafkaID(ev.Kafka.Cluster, sourceTopic, 0, 1)
	wk.find(t, "second", func(e *ingest.Event) bool { return e.ID == second })
}

// The records of one fetch, and the datagrams of a sender, share the
// commits: with one commit for each, a segment age of 200 ms would limit the
// ingestor to 5 records in one second. The records keep their order.
func TestIngestSharesCommits(t *testing.T) {
	const n = 300 // 60 s with one commit for each
	b, sh := newBroker(t), newShared(t)
	in := startIngestorWith(t, sh, func(c *config.Ingest) {
		c.Segment.MaxAge, c.Timeout = config.Duration(200*time.Millisecond), config.Duration(10*time.Second)
	})
	pb, _ := proto.Marshal(sampleTraces())
	recs := make([]*kgo.Record, n)
	for i := range recs {
		recs[i] = &kgo.Record{Topic: sourceTopic, Value: pb}
	}
	produceSource(t, b, recs...)
	rc := kafkaSource(t, b)
	if err := in.recv.ApplyKafka(rc); err != nil {
		t.Fatal(err)
	}
	eventuallyWithin(t, kafkaWait, "all records committed", func() bool { return committed(t, b, rc.GroupID) == n })

	before := ingest.Stats.ByProtocol()["jaeger_udp"].Accepted
	c, err := net.Dial("udp", in.addr[receiver.JaegerBinary])
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for range 50 {
		if _, err := c.Write(jaegerUDPBinary()); err != nil {
			t.Fatal(err)
		}
	}
	eventuallyWithin(t, 5*time.Second, "all datagrams committed", func() bool {
		return ingest.Stats.ByProtocol()["jaeger_udp"].Accepted-before == 50
	})
	if got := sourceOffsets(t, sh); len(got) != n || !slices.IsSorted(got) {
		t.Errorf("%d records in the archive, sorted %t; want %d in order", len(got), slices.IsSorted(got), n)
	}
}

// sourceOffsets are the offsets of the Kafka records in the archive, in
// the order of the archive.
func sourceOffsets(t *testing.T, sh *shared) []int64 {
	t.Helper()
	var out []int64
	for p := range sh.ar.Partitions() {
		streams, err := sh.ar.Streams(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range streams {
			ms, err := sh.ar.Committed(t.Context(), p, s, 0, 1000)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range ms {
				evs, err := sh.ar.Read(t.Context(), m)
				if err != nil {
					t.Fatal(err)
				}
				for _, ev := range evs {
					if ev.Kafka != nil {
						out = append(out, ev.Kafka.Offset)
					}
				}
			}
		}
	}
	return out
}

// With shared_storage.encryption.key, no telemetry is in the clear in
// the storage, and a reader with the key reads it.
func TestIngestEncrypted(t *testing.T) {
	c, err := storage.NewCipher("shared_storage", storage.Encryption{Key: "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	sh := newSharedWith(t, dir, c)
	in := startIngestor(t, sh)
	wk := startReader(t, sh)
	want := sampleTraces()
	if _, err := exportTraces(t, in.addr[receiver.GRPC], want); err != nil {
		t.Fatal(err)
	}
	ev := wk.event(t, ingest.ProtocolOTLP, ingest.EncodingProtobuf)
	checkCanonical(t, ev, want)
	wk.checkCaptured(t, ev)
	pb, _ := proto.Marshal(want)
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // the ingestor and the reader still write: a temporary file is gone
		}
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err == nil && (bytes.Contains(b, pb[len(pb)/2:]) || bytes.Contains(b, []byte("ing-a"))) {
			t.Errorf("%s has plaintext", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// failures are the events of all protocols that did not cross the
// boundary.
func failures() uint64 {
	var n uint64
	for _, c := range ingest.Stats.ByProtocol() {
		n += c.Failed
	}
	return n
}

// While the shared storage fails, OTLP and Arrow clients get a retryable
// error, never an OK; they succeed again when it is back.
func TestIngestStorageFailure(t *testing.T) {
	sh := newShared(t)
	in := startIngestor(t, sh)
	sh.down(true)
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
	sh.down(false)
	eventually(t, "grpc after recovery", func() bool {
		_, err := exportTraces(t, in.addr[receiver.GRPC], sampleTraces())
		return err == nil
	})
	eventually(t, "arrow after recovery", func() bool {
		return exp.Send(t.Context(), model.Traces, pb, nil) == nil
	})
	// The pipeline counts a request after the client has its answer.
	eventually(t, "the spans after recovery", func() bool {
		return in.p.Stats.Get(model.Traces).Summary().Items >= 4
	})
}

// An event over max_event_size goes to the archive with references to
// payload objects of the ingestor; the reader resolves them.
func TestIngestOversize(t *testing.T) {
	sh := newShared(t)
	in := startIngestorWith(t, sh, func(c *config.Ingest) { c.MaxEventSize = 3000 })
	wk := startReader(t, sh)
	big := sampleTraces()
	ss := big.ResourceSpans[0].ScopeSpans[0]
	for range 6 { // about 5 KB
		ss.Spans = append(ss.Spans, ss.Spans...)
	}
	pb, _ := proto.Marshal(big)
	if _, err := exportTraces(t, in.addr[receiver.GRPC], big); err != nil {
		t.Fatal(err)
	}
	ev := wk.event(t, ingest.ProtocolOTLP, ingest.EncodingProtobuf)
	if ev.RawRef == nil || ev.RawRef.Store != "archive" || len(ev.Raw.Data) != 0 || ev.CanonicalRef == nil {
		t.Fatalf("refs %+v %+v", ev.RawRef, ev.CanonicalRef)
	}
	key := "ingress/v1/default/payloads/ing-a.boot-1/" + ev.RawRef.Key
	stored, _, err := sh.st.Get(t.Context(), key, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := compression.Decode(compression.Zstd, bytes.NewReader(stored), 1<<20)
	if err != nil || !bytes.Equal(raw, pb) {
		t.Errorf("raw payload %s: %v", key, err)
	}
	checkCanonical(t, ev, big) // read back from the payload object
	wk.checkCaptured(t, ev)
	// Even without its payloads, an event can be too large: a request
	// that can never fit gets a non-retryable error.
	small := startIngestorWith(t, newShared(t), func(c *config.Ingest) { c.MaxEventSize = 10 })
	if _, err := exportTraces(t, small.addr[receiver.GRPC], big); status.Code(err) != codes.InvalidArgument {
		t.Errorf("grpc: %v, want InvalidArgument", err)
	}
	if code := post(t, "http://"+small.addr[receiver.HTTP]+"/v1/traces", "application/x-protobuf", pb); code !=
		http.StatusRequestEntityTooLarge {
		t.Errorf("http: %d, want 413", code)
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

func produceSource(t *testing.T, b *broker, recs ...*kgo.Record) {
	t.Helper()
	cl, err := kgo.NewClient(kgo.SeedBrokers(b.c.ListenAddrs()...))
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if err := cl.ProduceSync(t.Context(), recs...).FirstErr(); err != nil {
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

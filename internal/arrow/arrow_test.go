package arrow

import (
	"bytes"
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	arrowpb "github.com/open-telemetry/otel-arrow/go/api/experimental/arrow/v1"
	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"golang.org/x/net/http2/hpack"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/model"
)

func resource() *resourcepb.Resource {
	return &resourcepb.Resource{Attributes: []*commonpb.KeyValue{{
		Key: "service.name", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "checkout"}},
	}}}
}

func requests() map[model.Signal]proto.Message {
	return map[model.Signal]proto.Message{
		model.Traces: &coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{
			Resource: resource(),
			ScopeSpans: []*tracepb.ScopeSpans{{Scope: &commonpb.InstrumentationScope{}, Spans: []*tracepb.Span{{
				TraceId: []byte("0123456789abcdef"), SpanId: []byte("01234567"), Name: "GET /pay",
				StartTimeUnixNano: 1, EndTimeUnixNano: 2, Status: &tracepb.Status{},
			}}}},
		}}},
		model.Metrics: &colmetricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{
			Resource: resource(),
			ScopeMetrics: []*metricspb.ScopeMetrics{{Scope: &commonpb.InstrumentationScope{}, Metrics: []*metricspb.Metric{{
				Name: "requests",
				Data: &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{DataPoints: []*metricspb.NumberDataPoint{{
					TimeUnixNano: 5, Value: &metricspb.NumberDataPoint_AsInt{AsInt: 7},
				}}}},
			}}}},
		}}},
		model.Logs: &collogspb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{
			Resource: resource(),
			ScopeLogs: []*logspb.ScopeLogs{{Scope: &commonpb.InstrumentationScope{}, LogRecords: []*logspb.LogRecord{{
				TimeUnixNano: 3, SeverityText: "INFO",
				Body: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "paid"}},
			}}}},
		}}},
	}
}

type got struct {
	sig     model.Signal
	otlp    []byte
	headers map[string][]string
	md      metadata.MD
}

type recorder struct {
	mu   sync.Mutex
	reqs []got
	err  error
}

func (r *recorder) handle(ctx context.Context, sig model.Signal, otlp []byte, h map[string][]string) error {
	md, _ := metadata.FromIncomingContext(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reqs = append(r.reqs, got{sig, otlp, h, md})
	return r.err
}

func (r *recorder) all() []got {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]got(nil), r.reqs...)
}

// start serves the Arrow services on a local port and returns a client
// connection to it.
func start(t *testing.T, h Handler) *grpc.ClientConn {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	Register(srv, h)
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestRoundTrip(t *testing.T) {
	Sizes.Reset() // of the whole process
	rec := &recorder{}
	conn := start(t, rec.handle)
	exp := NewExporter(conn, "t-roundtrip", metadata.Pairs("x-api-key", "k"))
	defer exp.Close()
	want := requests()
	for range 2 { // the second batch uses the dictionaries of the first
		for _, sig := range Signals {
			raw, err := proto.Marshal(want[sig])
			if err != nil {
				t.Fatal(err)
			}
			if err := exp.Send(t.Context(), sig, raw, map[string][]string{"tenant": {"a"}}); err != nil {
				t.Fatalf("%s: %v", sig, err)
			}
		}
	}
	reqs := rec.all()
	if len(reqs) != 6 {
		t.Fatalf("got %d requests, want 6", len(reqs))
	}
	for _, g := range reqs {
		msg := model.NewRequest(g.sig)
		if err := proto.Unmarshal(g.otlp, msg); err != nil {
			t.Fatal(err)
		}
		if !proto.Equal(msg, want[g.sig]) {
			t.Errorf("%s: got %v, want %v", g.sig, msg, want[g.sig])
		}
		if g.headers["tenant"][0] != "a" || g.md.Get("x-api-key")[0] != "k" {
			t.Errorf("%s: headers %v, metadata %v", g.sig, g.headers, g.md)
		}
	}
	rows := Sizes.Rows(model.Traces)
	var recv, dest bool
	for _, r := range rows {
		recv = recv || (r.Side == SideReceiver && r.Batches >= 2 && r.ArrowBytes > 0 && r.OTLPBytes > 0 && r.OTLPZstdBytes > 0)
		dest = dest || (r.Side == SideDestination && r.Name == "t-roundtrip" && r.Batches == 2 && r.Ratio > 0)
		if r.Signal != model.Traces {
			t.Errorf("row of %s", r.Signal)
		}
	}
	if !recv || !dest {
		t.Errorf("size rows: %+v", rows)
	}
}

func TestHandlerError(t *testing.T) {
	rec := &recorder{err: status.Error(codes.ResourceExhausted, "slow down")}
	exp := NewExporter(start(t, rec.handle), "t-err", nil)
	defer exp.Close()
	raw, _ := proto.Marshal(requests()[model.Logs])
	err := exp.Send(t.Context(), model.Logs, raw, nil)
	if st := status.Convert(err); st.Code() != codes.ResourceExhausted || st.Message() != "slow down" {
		t.Fatalf("got %v", err)
	}
	// The stream stays open after a rejected batch.
	rec.mu.Lock()
	rec.err = errors.New("plain")
	rec.mu.Unlock()
	if err := exp.Send(t.Context(), model.Logs, raw, nil); status.Code(err) != codes.Internal {
		t.Fatalf("plain error: %v", err)
	}
}

func TestSendErrors(t *testing.T) {
	rec := &recorder{}
	exp := NewExporter(start(t, rec.handle), "t-bad", nil)
	defer exp.Close()
	if err := exp.Send(t.Context(), "profiles", nil, nil); status.Code(err) != codes.InvalidArgument {
		t.Errorf("unknown signal: %v", err)
	}
	if err := exp.Send(t.Context(), model.Traces, []byte{0xff, 0xff}, nil); status.Code(err) != codes.InvalidArgument {
		t.Errorf("bad protobuf: %v", err)
	}
}

func TestUnimplemented(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer() // no Arrow services
	go func() { _ = srv.Serve(ln) }()
	defer srv.Stop()
	conn, _ := grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	defer func() { _ = conn.Close() }()
	exp := NewExporter(conn, "t-unimpl", nil)
	defer exp.Close()
	raw, _ := proto.Marshal(requests()[model.Traces])
	if err := exp.Send(t.Context(), model.Traces, raw, nil); status.Code(err) != codes.Unimplemented {
		t.Fatalf("got %v", err)
	}
}

func TestTimeout(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	exp := NewExporter(start(t, func(context.Context, model.Signal, []byte, map[string][]string) error {
		<-block
		return nil
	}), "t-timeout", nil)
	defer exp.Close()
	raw, _ := proto.Marshal(requests()[model.Traces])
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := exp.Send(ctx, model.Traces, raw, nil); status.Code(err) != codes.DeadlineExceeded {
		t.Fatalf("got %v", err)
	}
}

// A server that accepts the connection and then says nothing does not hold
// a send longer than its timeout. A send that waited for another one too
// long is not sent.
func TestSilentServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conn, err := grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	exp := NewExporter(conn, "t-silent", nil)
	raw, _ := proto.Marshal(requests()[model.Traces])
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	t0 := time.Now()
	for range 2 {
		if err := exp.Send(ctx, model.Traces, raw, nil); status.Code(err) != codes.DeadlineExceeded {
			t.Fatalf("got %v", err)
		}
	}
	exp.Close()
	if d := time.Since(t0); d > 5*time.Second {
		t.Errorf("the sends took %s", d)
	}
}

// blockedClient is a stream whose Send waits for the end of the stream.
type blockedClient struct {
	batchClient
	ctx context.Context
}

func (b blockedClient) Send(*arrowpb.BatchArrowRecords) error {
	<-b.ctx.Done()
	return b.ctx.Err()
}

// A server that does not read blocks Send: the timeout ends it.
func TestSendBlocked(t *testing.T) {
	sctx, end := context.WithCancel(t.Context())
	s := &stream{cli: blockedClient{ctx: sctx}, cancel: end}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := s.roundTrip(ctx, nil); status.Code(err) != codes.DeadlineExceeded {
		t.Fatalf("got %v", err)
	}
}

// rawStream sends hand-made batches to the receiver.
func rawStream(t *testing.T, conn *grpc.ClientConn) arrowpb.ArrowTracesService_ArrowTracesClient {
	t.Helper()
	cli, err := arrowpb.NewArrowTracesServiceClient(conn).ArrowTraces(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return cli
}

func TestBadBatches(t *testing.T) {
	rec := &recorder{}
	cli := rawStream(t, start(t, rec.handle))
	bad := []*arrowpb.BatchArrowRecords{
		{BatchId: 1, Headers: []byte{0xff, 0xff, 0xff}},
		{BatchId: 2, ArrowPayloads: []*arrowpb.ArrowPayload{{
			SchemaId: "x", Type: arrowpb.ArrowPayloadType_SPANS, Record: []byte("not arrow"),
		}}},
	}
	for _, bar := range bad {
		if err := cli.Send(bar); err != nil {
			t.Fatal(err)
		}
		st, err := cli.Recv()
		if err != nil || st.GetBatchId() != bar.GetBatchId() || st.GetStatusCode() != arrowpb.StatusCode_INVALID_ARGUMENT {
			t.Errorf("batch %d: %v %v", bar.GetBatchId(), st, err)
		}
	}
	if err := cli.CloseSend(); err != nil {
		t.Fatal(err)
	}
	if len(rec.all()) != 0 {
		t.Error("a bad batch reached the handler")
	}
}

func TestServerEndsStream(t *testing.T) {
	// A server that answers nothing and ends each stream at once.
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	arrowpb.RegisterArrowTracesServiceServer(srv, ender{})
	go func() { _ = srv.Serve(ln) }()
	defer srv.Stop()
	conn, _ := grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	defer func() { _ = conn.Close() }()
	exp := NewExporter(conn, "t-end", nil)
	defer exp.Close()
	raw, _ := proto.Marshal(requests()[model.Traces])
	if err := exp.Send(t.Context(), model.Traces, raw, nil); status.Code(err) != codes.Unavailable {
		t.Fatalf("got %v", err)
	}
}

type ender struct {
	arrowpb.UnimplementedArrowTracesServiceServer
}

func (ender) ArrowTraces(arrowpb.ArrowTracesService_ArrowTracesServer) error { return nil }

func TestWrongBatchID(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	arrowpb.RegisterArrowTracesServiceServer(srv, wrongID{})
	go func() { _ = srv.Serve(ln) }()
	defer srv.Stop()
	conn, _ := grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	defer func() { _ = conn.Close() }()
	exp := NewExporter(conn, "t-id", nil)
	defer exp.Close()
	raw, _ := proto.Marshal(requests()[model.Traces])
	if err := exp.Send(t.Context(), model.Traces, raw, nil); status.Code(err) != codes.Internal {
		t.Fatalf("got %v", err)
	}
}

type wrongID struct {
	arrowpb.UnimplementedArrowTracesServiceServer
}

func (wrongID) ArrowTraces(st arrowpb.ArrowTracesService_ArrowTracesServer) error {
	if _, err := st.Recv(); err != nil {
		return err
	}
	return st.Send(&arrowpb.BatchStatus{BatchId: 99})
}

func TestCodes(t *testing.T) {
	for c := range arrowCodes {
		if fromArrowCode(toArrowCode(c)) != c {
			t.Errorf("%v does not round-trip", c)
		}
	}
	if toArrowCode(codes.NotFound) != arrowpb.StatusCode_INTERNAL || fromArrowCode(99) != codes.Unknown {
		t.Error("unknown codes")
	}
}

func TestHeaders(t *testing.T) {
	e := newHeaderEncoder()
	if b, err := e.encode(nil); b != nil || err != nil {
		t.Errorf("empty: %v %v", b, err)
	}
	b, err := e.encode(map[string][]string{"a": {"1", "2"}})
	if err != nil {
		t.Fatal(err)
	}
	h, err := decodeHeaders(hpack.NewDecoder(4096, nil), b)
	if err != nil || len(h["a"]) != 2 {
		t.Errorf("got %v %v", h, err)
	}
}

func TestSizeStats(t *testing.T) {
	s := &SizeStats{}
	big := bytes.Repeat([]byte("a"), 1000)
	s.Add(SideDestination, "b", model.Logs, 10, make([]byte, 40))
	s.Add(SideDestination, "a", model.Logs, 10, make([]byte, 10), make([]byte, 10))
	s.Add(SideDestination, "a", model.Traces, 0, big)
	s.Add(SideReceiver, "", model.Logs, -1, make([]byte, 5))
	rows := s.Rows("")
	if len(rows) != 4 || rows[0].Side != SideReceiver || rows[1].Name != "a" || rows[1].Signal != model.Traces ||
		rows[2].Ratio != 2 || rows[1].Ratio != 0 || rows[0].ArrowBytes != 0 {
		t.Errorf("rows: %+v", rows)
	}
	if z := rows[1].OTLPZstdBytes; z == 0 || z >= 1000 || rows[2].RatioZstd <= 0 {
		t.Errorf("zstd: %+v", rows)
	}
	if len(s.Rows(model.Logs)) != 3 {
		t.Error("signal filter")
	}
	s.Reset()
	if len(s.Rows("")) != 0 {
		t.Error("reset")
	}
}

package e2e

import (
	"context"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/stats"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/eenchev/otel-swissknife/internal/compression"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
)

// reply is what the fake backend answers to one attempt. The zero value
// is a plain success.
type reply struct {
	code     codes.Code // gRPC error code; OK is a success
	http     int        // HTTP status; 0 maps from code
	rejected int64      // partial success: rejected items
}

// fakeBackend is an OTLP backend (gRPC and HTTP) that counts every attempt
// and answers by a script: script(n) is the reply to attempt n (from 1).
type fakeBackend struct {
	t      testing.TB
	script func(n int) reply

	mu       sync.Mutex
	attempts map[model.Signal]int
	items    map[model.Signal]int // items of the attempts that succeeded
	enc      []string             // Content-Encoding or grpc-encoding of each attempt
	ctype    []string             // HTTP Content-Type of each attempt

	grpcAddr string
	httpURL  string
}

func newFakeBackend(tb testing.TB, script func(n int) reply) *fakeBackend {
	tb.Helper()
	t := tb
	if script == nil {
		script = func(int) reply { return reply{} }
	}
	b := &fakeBackend{t: t, script: script, attempts: map[model.Signal]int{}, items: map[model.Signal]int{}}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gs := grpc.NewServer(grpc.UnknownServiceHandler(b.grpcHandler), grpc.StatsHandler(encodingSpy{b}))
	go func() { _ = gs.Serve(lis) }()
	hs := httptest.NewServer(http.HandlerFunc(b.httpHandler))
	b.grpcAddr, b.httpURL = lis.Addr().String(), hs.URL
	t.Cleanup(func() { gs.Stop(); hs.Close() })
	return b
}

// attempt records one attempt and returns its reply.
func (b *fakeBackend) attempt(sig model.Signal, enc, ctype string, msg proto.Message) reply {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.attempts[sig]++
	b.enc = append(b.enc, enc)
	b.ctype = append(b.ctype, ctype)
	r := b.script(b.attempts[sig])
	if r.code == codes.OK && r.http < 300 {
		b.items[sig] += model.CountItems(msg)
	}
	return r
}

func (b *fakeBackend) counts(sig model.Signal) (attempts, items int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.attempts[sig], b.items[sig]
}

func (b *fakeBackend) lastEncoding() (enc, ctype string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.enc) == 0 {
		return "", ""
	}
	return b.enc[len(b.enc)-1], b.ctype[len(b.ctype)-1]
}

// grpcSignals maps the gRPC Export method of each signal.
var grpcSignals = map[string]model.Signal{
	"/opentelemetry.proto.collector.trace.v1.TraceService/Export":                  model.Traces,
	"/opentelemetry.proto.collector.metrics.v1.MetricsService/Export":              model.Metrics,
	"/opentelemetry.proto.collector.logs.v1.LogsService/Export":                    model.Logs,
	"/opentelemetry.proto.collector.profiles.v1development.ProfilesService/Export": model.Profiles,
}

func grpcMethod(sig model.Signal) string {
	for m, s := range grpcSignals {
		if s == sig {
			return m
		}
	}
	return ""
}

func (b *fakeBackend) grpcHandler(_ any, ss grpc.ServerStream) error {
	method, _ := grpc.MethodFromServerStream(ss)
	sig, ok := grpcSignals[method]
	if !ok {
		return status.Error(codes.Unimplemented, method)
	}
	msg := model.NewRequest(sig)
	if err := ss.RecvMsg(msg); err != nil {
		return err
	}
	enc, _ := ss.Context().Value(encKey{}).(*string)
	r := b.attempt(sig, *enc, "", msg)
	if r.code != codes.OK {
		return status.Error(r.code, "scripted failure")
	}
	return ss.SendMsg(exportResponse(sig, r.rejected))
}

func (b *fakeBackend) httpHandler(w http.ResponseWriter, req *http.Request) {
	var sig model.Signal
	for _, s := range model.AllSignals {
		if req.URL.Path == s.HTTPPath() {
			sig = s
		}
	}
	if sig == "" {
		http.NotFound(w, req)
		return
	}
	enc := req.Header.Get("Content-Encoding")
	data, err := compression.Decode(enc, req.Body, 64<<20)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	_, _ = io.Copy(io.Discard, req.Body)
	ct, _, _ := mime.ParseMediaType(req.Header.Get("Content-Type"))
	msg := model.NewRequest(sig)
	if ct == "application/json" {
		err = otlpjson.Unmarshal(data, msg)
	} else {
		err = proto.Unmarshal(data, msg)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	r := b.attempt(sig, enc, ct, msg)
	if r.http >= 300 || r.code != codes.OK {
		code := r.http
		if code == 0 {
			code = httpStatusOf(r.code)
		}
		http.Error(w, "scripted failure", code)
		return
	}
	out, _ := proto.Marshal(exportResponse(sig, r.rejected))
	w.Header().Set("Content-Type", "application/x-protobuf")
	_, _ = w.Write(out)
}

type encKey struct{}

// encodingSpy records the grpc-encoding of each call (gRPC hides it from
// the metadata) in the call's context.
type encodingSpy struct{ b *fakeBackend }

func (encodingSpy) TagRPC(ctx context.Context, _ *stats.RPCTagInfo) context.Context {
	return context.WithValue(ctx, encKey{}, new(string))
}

func (encodingSpy) HandleRPC(ctx context.Context, s stats.RPCStats) {
	if h, ok := s.(*stats.InHeader); ok {
		if p, ok := ctx.Value(encKey{}).(*string); ok {
			*p = h.Compression
		}
	}
}

func (encodingSpy) TagConn(ctx context.Context, _ *stats.ConnTagInfo) context.Context { return ctx }
func (encodingSpy) HandleConn(context.Context, stats.ConnStats)                       {}

func httpStatusOf(c codes.Code) int {
	switch c { //nolint:exhaustive // the fake backend scripts only these codes
	case codes.Unavailable:
		return http.StatusServiceUnavailable
	case codes.ResourceExhausted:
		return http.StatusTooManyRequests
	case codes.InvalidArgument:
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

// exportResponse is the Export response of a signal, with a partial
// success of rejected items when rejected > 0.
func exportResponse(sig model.Signal, rejected int64) proto.Message {
	resp := emptyResponse(sig)
	if rejected > 0 {
		m := resp.ProtoReflect()
		ps := m.Mutable(m.Descriptor().Fields().ByName("partial_success")).Message()
		ps.Set(ps.Descriptor().Fields().ByNumber(1), protoreflect.ValueOfInt64(rejected))
		ps.Set(ps.Descriptor().Fields().ByName("error_message"), protoreflect.ValueOfString("scripted partial success"))
	}
	return resp
}

// rejectedOf reads the rejected items of a response's partial success.
func rejectedOf(resp proto.Message) int64 {
	m := resp.ProtoReflect()
	fd := m.Descriptor().Fields().ByName("partial_success")
	if !m.Has(fd) {
		return 0
	}
	ps := m.Get(fd).Message()
	return ps.Get(ps.Descriptor().Fields().ByNumber(1)).Int()
}

// exportGRPC sends one request to a gRPC receiver, with an optional
// compressor (gzip, zstd, snappy).
func exportGRPC(addr string, sig model.Signal, req proto.Message, comp string) (proto.Message, error) {
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecureCreds()))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	var opts []grpc.CallOption
	if comp != "" && comp != compression.None {
		opts = append(opts, grpc.UseCompressor(comp))
	}
	resp := emptyResponse(sig)
	err = conn.Invoke(context.Background(), grpcMethod(sig), req, resp, opts...)
	return resp, err
}

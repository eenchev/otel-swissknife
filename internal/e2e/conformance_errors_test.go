package e2e

import (
	"net/http"
	"strings"
	"testing"
	"time"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/eenchev/otel-swissknife/internal/compression"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// garbage is a body that is not a valid OTLP message: field 1 holds bytes
// that are no valid protobuf.
var garbage = &wrapperspb.BytesValue{Value: []byte{0xff, 0xff, 0xff, 0xff}}

// limitNode is a node whose receivers take at most 1 MiB per request.
func limitNode(t *testing.T, b *fakeBackend) *node {
	t.Helper()
	n := start(t, "primary", backendDest(b, tGRPC, "", false))
	for _, kind := range []string{receiver.GRPC, receiver.HTTP} {
		if err := n.recv.Apply(kind, config.Listener{Listen: "127.0.0.1:0", MaxRequestSize: 1 << 20}); err != nil {
			t.Fatal(err)
		}
	}
	st := n.recv.Status()
	n.grpcAddr, n.httpAddr = st[0].Address, st[1].Address
	return n
}

// padTraces is a traces request of about size bytes: one span with a
// large attribute.
func padTraces(size int) proto.Message {
	return testutil.Traces("conf", testutil.Span(1, 1, 0, "big", tracepb.Span_SPAN_KIND_SERVER, 1, false,
		testutil.Str("pad", strings.Repeat("x", size))))
}

func codeOf(err error) codes.Code { return status.Code(err) }

// Malformed, oversized and unsupported requests are refused with the OTLP
// status and never reach the backend.
func TestConformanceRefused(t *testing.T) {
	b := newFakeBackend(t, nil)
	n := limitNode(t, b)
	httpURL := "http://" + n.httpAddr + model.Traces.HTTPPath()
	raw, _ := proto.Marshal(sample(model.Traces))
	bomb, _ := proto.Marshal(padTraces(2 << 20))
	cases := []struct {
		name string
		do   func() result
		code codes.Code
		http int
	}{
		{"transport=grpc/payload=malformed", func() result {
			_, err := exportGRPC(n.grpcAddr, model.Traces, garbage, "")
			return result{code: codeOf(err), err: err}
		}, codes.InvalidArgument, 0},
		{"transport=grpc/payload=oversized", func() result {
			_, err := exportGRPC(n.grpcAddr, model.Traces, padTraces(2<<20), "")
			return result{code: codeOf(err), err: err}
		}, codes.ResourceExhausted, 0},
		{"transport=http/protobuf/payload=malformed", func() result {
			return postOTLP(t, httpURL, model.Traces, "application/x-protobuf", "", []byte{0xff, 0xff, 0xff})
		}, 0, http.StatusBadRequest},
		{"transport=http/json/payload=malformed", func() result {
			return postOTLP(t, httpURL, model.Traces, "application/json", "", []byte("{not json"))
		}, 0, http.StatusBadRequest},
		{"transport=http/protobuf/payload=oversized", func() result {
			return postOTLP(t, httpURL, model.Traces, "application/x-protobuf", "", bomb)
		}, 0, http.StatusRequestEntityTooLarge},
		{"transport=http/protobuf/payload=oversized-after-gzip", func() result {
			return postOTLP(t, httpURL, model.Traces, "application/x-protobuf", compression.Gzip, bomb)
		}, 0, http.StatusRequestEntityTooLarge},
		{"transport=http/protobuf/payload=unsupported-content-type", func() result {
			return postOTLP(t, httpURL, model.Traces, "text/plain", "", raw)
		}, 0, http.StatusUnsupportedMediaType},
		{"transport=http/protobuf/payload=unsupported-encoding", func() result {
			return postOTLP(t, httpURL, model.Traces, "application/x-protobuf", "br", raw)
		}, 0, http.StatusUnsupportedMediaType},
		{"transport=http/protobuf/payload=wrong-method", func() result {
			res, err := http.Get(httpURL)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			return result{http: res.StatusCode}
		}, 0, http.StatusMethodNotAllowed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := c.do()
			if r.code != c.code || r.http != c.http {
				t.Errorf("expected: gRPC %v / HTTP %d; got %v", c.code, c.http, r)
			}
		})
	}
	if a, _ := b.counts(model.Traces); a != 0 {
		t.Errorf("expected: refused requests never reach the backend; got %d attempts", a)
	}
}

// A partial success from the backend reaches the client, and the proxy does
// not send the accepted data again, even with proxy retries on.
func TestConformancePartialSuccess(t *testing.T) {
	for _, tr := range transports {
		for _, sig := range model.AllSignals {
			t.Run(caseName(tr, sig, compression.None)+"/backend=partial", func(t *testing.T) {
				b := newFakeBackend(t, func(int) reply { return reply{rejected: 1} })
				n := start(t, "primary", backendDest(b, tGRPC, "", true))
				r := sendOTLP(t, n, tr, sig, sample(sig), "")
				if r.err != nil || r.resp == nil || rejectedOf(r.resp) != 1 {
					t.Fatalf("expected: success with partial_success rejected=1; got %v, rejected %d", r, rejectedOfSafe(r.resp))
				}
				time.Sleep(100 * time.Millisecond) // a resend would happen in this time
				if a, _ := b.counts(sig); a != 1 {
					t.Errorf("expected: 1 attempt, accepted data is not resent; got %d attempts", a)
				}
			})
		}
	}
}

func rejectedOfSafe(m proto.Message) int64 {
	if m == nil {
		return 0
	}
	return rejectedOf(m)
}

// Retry behavior per destination protocol: retryable failures are retried
// by the proxy until a success, then never again; permanent failures are
// not retried; with proxy retries off (the primary default) the client
// gets the failure to retry itself.
func TestConformanceRetry(t *testing.T) {
	flaky := func(n int) reply {
		if n <= 2 {
			return reply{code: codes.Unavailable}
		}
		return reply{}
	}
	permanent := func(int) reply { return reply{code: codes.InvalidArgument} }
	down := func(int) reply { return reply{code: codes.Unavailable} }
	cases := []struct {
		name     string
		script   func(int) reply
		retry    bool
		attempts int
		code     codes.Code
		http     int
	}{
		{"backend=unavailable-twice/proxy-retry=on", flaky, true, 3, codes.OK, http.StatusOK},
		{"backend=invalid-argument/proxy-retry=on", permanent, true, 1, codes.InvalidArgument, http.StatusBadRequest},
		{"backend=unavailable/proxy-retry=off", down, false, 1, codes.Unavailable, http.StatusServiceUnavailable},
	}
	for _, dest := range transports {
		for _, in := range []string{tGRPC, tProto} {
			for _, c := range cases {
				t.Run("destination="+dest+"/"+caseName(in, model.Traces, compression.None)+"/"+c.name, func(t *testing.T) {
					b := newFakeBackend(t, c.script)
					n := start(t, "primary", backendDest(b, dest, "", c.retry))
					r := sendOTLP(t, n, in, model.Traces, sample(model.Traces), "")
					if (in == tGRPC && r.code != c.code) || (in != tGRPC && r.http != c.http) {
						t.Fatalf("expected: gRPC %v / HTTP %d at the client; got %v", c.code, c.http, r)
					}
					time.Sleep(100 * time.Millisecond)
					if a, _ := b.counts(model.Traces); a != c.attempts {
						t.Errorf("expected: %d attempts at the backend; got %d", c.attempts, a)
					}
				})
			}
		}
	}
}

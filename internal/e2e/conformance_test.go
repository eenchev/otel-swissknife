package e2e

// The OTLP conformance suite (docs/conformance.md). Every case name has the
// form transport=…/payload=…/signal=…/compression=…, and every failure
// says the expected behavior, so a CI log names the broken combination.

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	colprofilespb "go.opentelemetry.io/proto/otlp/collector/profiles/v1development"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/compression"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func insecureCreds() credentials.TransportCredentials { return insecure.NewCredentials() }

func emptyResponse(sig model.Signal) proto.Message {
	switch sig {
	case model.Traces:
		return &coltracepb.ExportTraceServiceResponse{}
	case model.Metrics:
		return &colmetricspb.ExportMetricsServiceResponse{}
	case model.Profiles:
		return &colprofilespb.ExportProfilesServiceResponse{}
	case model.Logs:
	}
	return &collogspb.ExportLogsServiceResponse{}
}

// sample is a request of each signal with 3 items.
func sample(sig model.Signal) proto.Message {
	switch sig {
	case model.Traces:
		return testutil.Traces("conf",
			testutil.Span(1, 1, 0, "a", tracepb.Span_SPAN_KIND_SERVER, 5, false),
			testutil.Span(1, 2, 1, "b", tracepb.Span_SPAN_KIND_CLIENT, 3, false),
			testutil.Span(1, 3, 1, "c", tracepb.Span_SPAN_KIND_INTERNAL, 1, false))
	case model.Metrics:
		return testutil.Gauge("conf", "g", 3)
	case model.Profiles:
		req := testutil.Profiles("conf", "cpu/nanoseconds", 1, testutil.Stack{Frames: []string{"f"}, Value: 1})
		for _, id := range []byte{2, 3} {
			more := testutil.Profiles("conf", "cpu/nanoseconds", id, testutil.Stack{Frames: []string{"f"}, Value: 1})
			rp := req.ResourceProfiles[0].ScopeProfiles[0]
			rp.Profiles = append(rp.Profiles, more.ResourceProfiles[0].ScopeProfiles[0].Profiles...)
		}
		return req
	case model.Logs:
	}
	return testutil.Logs("conf", logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "a", "b", "c")
}

// Inbound transports and payload forms.
const (
	tGRPC  = "grpc"
	tProto = "http/protobuf"
	tJSON  = "http/json"
)

var transports = []string{tGRPC, tProto, tJSON}

func caseName(transport string, sig model.Signal, comp string) string {
	payload := "protobuf"
	if transport == tJSON {
		payload = "json"
	}
	return fmt.Sprintf("transport=%s/payload=%s/signal=%s/compression=%s", transport, payload, sig, comp)
}

// result is the answer of one export: a gRPC code or an HTTP status, and
// the decoded response on success.
type result struct {
	code codes.Code
	http int
	resp proto.Message
	err  error
}

func (r result) String() string {
	if r.http != 0 {
		return fmt.Sprintf("HTTP %d (%v)", r.http, r.err)
	}
	return fmt.Sprintf("gRPC %v (%v)", r.code, r.err)
}

// sendOTLP exports req to a node over the given transport and compression.
func sendOTLP(t *testing.T, n *node, transport string, sig model.Signal, req proto.Message, comp string) result {
	t.Helper()
	if transport == tGRPC {
		resp, err := exportGRPC(n.grpcAddr, sig, req, comp)
		return result{code: status.Code(err), resp: resp, err: err}
	}
	var body []byte
	var err error
	ctype := "application/x-protobuf"
	if transport == tJSON {
		ctype = "application/json"
		body, err = otlpjson.Marshal(req)
	} else {
		body, err = proto.Marshal(req)
	}
	if err != nil {
		t.Fatal(err)
	}
	return postOTLP(t, "http://"+n.httpAddr+sig.HTTPPath(), sig, ctype, comp, body)
}

// postOTLP posts a raw body; comp is the Content-Encoding, and the body is
// compressed with it when compressible.
func postOTLP(t *testing.T, url string, sig model.Signal, ctype, comp string, body []byte) result {
	t.Helper()
	if comp != "" && comp != compression.None && compressible(comp) {
		var err error
		if body, err = compression.Encode(comp, body); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	hr, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	hr.Header.Set("Content-Type", ctype)
	if comp != "" && comp != compression.None {
		hr.Header.Set("Content-Encoding", comp)
	}
	res, err := http.DefaultClient.Do(hr)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	r := result{http: res.StatusCode}
	if res.StatusCode != http.StatusOK {
		r.err = fmt.Errorf("%s", bytes.TrimSpace(data))
		return r
	}
	r.resp = emptyResponse(sig)
	if ctype == "application/json" {
		r.err = otlpjson.Unmarshal(data, r.resp)
	} else {
		r.err = proto.Unmarshal(data, r.resp)
	}
	return r
}

func compressible(comp string) bool {
	for _, c := range compression.Names {
		if c == comp {
			return true
		}
	}
	return false
}

// backendDest is a destination at the fake backend for every signal.
func backendDest(b *fakeBackend, protocol, comp string, retry bool) config.Destination {
	d := config.Destination{
		Name: "backend", Protocol: protocol, Compression: comp, Primary: true, Signals: model.AllSignals,
		Timeout: config.Duration(2 * time.Second), TLS: config.TLS{Insecure: true},
		Retry: config.Retry{
			Enabled: &retry, InitialInterval: config.Duration(10 * time.Millisecond), MaxInterval: config.Duration(20 * time.Millisecond),
			MaxElapsedTime: config.Duration(2 * time.Second),
		},
	}
	d.Endpoint = b.grpcAddr
	if protocol != tGRPC {
		d.Endpoint = b.httpURL
	}
	return d
}

// expectOK checks a successful export and that the backend got the items
// exactly once.
func expectOK(t *testing.T, b *fakeBackend, sig model.Signal, r result) {
	t.Helper()
	if r.err != nil || r.code != codes.OK || (r.http != 0 && r.http != http.StatusOK) {
		t.Fatalf("expected: success (gRPC OK / HTTP 200); got %v", r)
	}
	eventually(t, "the backend to get the items", func() bool { _, items := b.counts(sig); return items == 3 })
	if a, items := b.counts(sig); a != 1 || items != 3 {
		t.Errorf("expected: 1 attempt with 3 items at the backend; got %d attempts, %d items", a, items)
	}
}

// Every inbound transport, payload form, compression and signal is
// accepted and forwarded once.
func TestConformanceInbound(t *testing.T) {
	for _, tr := range transports {
		for _, comp := range compression.Names {
			for _, sig := range model.AllSignals {
				t.Run(caseName(tr, sig, comp), func(t *testing.T) {
					b := newFakeBackend(t, nil)
					n := start(t, "primary", backendDest(b, tGRPC, "", false))
					expectOK(t, b, sig, sendOTLP(t, n, tr, sig, sample(sig), comp))
				})
			}
		}
	}
}

// Every destination protocol and compression sends each signal once, with
// the right encoding headers.
func TestConformanceForward(t *testing.T) {
	for _, proto := range transports {
		for _, comp := range compression.Names {
			for _, sig := range model.AllSignals {
				t.Run("forward/"+caseName(proto, sig, comp), func(t *testing.T) {
					b := newFakeBackend(t, nil)
					n := start(t, "primary", backendDest(b, proto, comp, false))
					expectOK(t, b, sig, sendOTLP(t, n, tGRPC, sig, sample(sig), ""))
					checkEncoding(t, b, proto, comp)
				})
			}
		}
	}
}

func checkEncoding(t *testing.T, b *fakeBackend, protocol, comp string) {
	t.Helper()
	enc, ctype := b.lastEncoding()
	wantEnc := comp
	if comp == compression.None {
		wantEnc = ""
	}
	if protocol == tGRPC && enc == "identity" {
		enc = ""
	}
	if enc != wantEnc {
		t.Errorf("expected: encoding %q at the backend; got %q", wantEnc, enc)
	}
	wantType := map[string]string{tProto: "application/x-protobuf", tJSON: "application/json"}[protocol]
	if ctype != wantType {
		t.Errorf("expected: content type %q at the backend; got %q", wantType, ctype)
	}
}

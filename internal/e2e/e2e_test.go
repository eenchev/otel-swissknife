// Package e2e runs a proxy in front of a backend (another instance in sink
// mode, or a fake HTTP server) and checks the whole flow.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/loadgen"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/replay"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

type node struct {
	p        *pipeline.Pipeline
	recv     *receiver.Receivers
	grpcAddr string
	httpAddr string
	api      *httptest.Server
}

func start(tb testing.TB, mode string, dests ...config.Destination) *node {
	tb.Helper()
	return startWith(tb, mode, nil, dests...)
}

// startWith is start; mut changes the API server before it starts.
func startWith(tb testing.TB, mode string, mut func(*api.Server), dests ...config.Destination) *node {
	tb.Helper()
	t := tb
	fwd, err := forwarder.NewManager(mode, dests)
	if err != nil {
		t.Fatal(err)
	}
	caps := capture.NewManager(100, "")
	reg := stats.NewRegistry()
	fwd.SetStats(reg)
	p := pipeline.New(reg, caps, fwd, 100, 1)
	r := receiver.New(p)
	if err := r.Apply(receiver.GRPC, config.Listener{Listen: "127.0.0.1:0"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Apply(receiver.HTTP, config.Listener{Listen: "127.0.0.1:0"}); err != nil {
		t.Fatal(err)
	}
	st := r.Status()
	srv := &api.Server{Core: &app.Core{
		P: p, Receivers: r, Config: config.Default(), Version: "test", Composer: &compose.Sender{P: p},
		Replays: &replay.Manager{P: p, Caps: caps}, Loads: &loadgen.Manager{P: p},
	}, MetricsPath: "/metrics"}
	if mut != nil {
		mut(srv)
	}
	n := &node{p: p, recv: r, grpcAddr: st[0].Address, httpAddr: st[1].Address, api: httptest.NewServer(srv.Handler())}
	t.Cleanup(func() {
		n.api.Close()
		srv.Loads.Close()
		srv.Replays.Close()
		r.Close(context.Background())
		p.Close()
		fwd.Close()
	})
	return n
}

func grpcDest(name, addr string) config.Destination {
	return config.Destination{
		Name: name, Endpoint: addr, Protocol: "grpc", TLS: config.TLS{Insecure: true}, Primary: true,
		Timeout: config.Duration(2 * time.Second),
	}
}

func httpDest(name, url string) config.Destination {
	return config.Destination{Name: name, Endpoint: url, Protocol: "http/protobuf", Timeout: config.Duration(2 * time.Second)}
}

func exportTraces(t *testing.T, addr string, req *coltracepb.ExportTraceServiceRequest, md ...string) (*coltracepb.ExportTraceServiceResponse, error) {
	t.Helper()
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if len(md) > 0 {
		ctx = metadata.AppendToOutgoingContext(ctx, md...)
	}
	resp := &coltracepb.ExportTraceServiceResponse{}
	err = conn.Invoke(ctx, "/opentelemetry.proto.collector.trace.v1.TraceService/Export", req, resp)
	return resp, err
}

func eventually(tb testing.TB, what string, cond func() bool) {
	tb.Helper()
	eventuallyWithin(tb, 30*time.Second, what, cond)
}

func eventuallyWithin(tb testing.TB, d time.Duration, what string, cond func() bool) {
	tb.Helper()
	t := tb
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func getJSON(t *testing.T, url string, v any) {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d %s", url, res.StatusCode, b)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
}

func postJSON(t *testing.T, url string, body any) (code int, respBody []byte) {
	t.Helper()
	return sendJSON(t, http.MethodPost, url, body)
}

func putJSON(t *testing.T, url string, body any) (code int, respBody []byte) {
	t.Helper()
	return sendJSON(t, http.MethodPut, url, body)
}

func deleteReq(t *testing.T, url string) (code int, respBody []byte) {
	t.Helper()
	return sendJSON(t, http.MethodDelete, url, nil)
}

func sendJSON(t *testing.T, method, url string, body any) (code int, respBody []byte) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, url, r)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, out
}

func sampleTraces() *coltracepb.ExportTraceServiceRequest {
	return testutil.Traces("checkout",
		testutil.Span(1, 1, 0, "GET /pay", tracepb.Span_SPAN_KIND_SERVER, 30, true, testutil.Str("http.route", "/pay")),
		testutil.Span(1, 2, 1, "SELECT", tracepb.Span_SPAN_KIND_CLIENT, 5, false))
}

// A request flows client -> proxy -> backend (gRPC primary and HTTP
// secondary), is counted on both sides and captured with every backend's
// answer.
func TestForwardAndCapture(t *testing.T) {
	backend := start(t, "async")
	proxy := start(t, "primary", grpcDest("grpc-backend", backend.grpcAddr), httpDest("http-backend", "http://"+backend.httpAddr))

	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces(), "authorization", "Bearer x"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "backend to get both copies", func() bool { return backend.p.Stats.Get(model.Traces).Summary().Items == 4 })
	// Inspection is asynchronous: wait for the counts, do not read them once.
	eventually(t, "proxy stats", func() bool {
		sum := proxy.p.Stats.Get(model.Traces).Summary()
		return sum.Items == 2 && sum.ByTransport["grpc"] == 1
	})
	// Backend sees both transports.
	eventually(t, "backend transports", func() bool {
		bt := backend.p.Stats.Get(model.Traces).Summary().ByTransport
		return bt["grpc"] == 1 && bt["http/protobuf"] == 1
	})

	var page struct {
		Items []struct {
			Name    string `json:"name"`
			Request struct {
				Status       string            `json:"status"`
				Headers      map[string]string `json:"headers"`
				Destinations []struct {
					Destination string `json:"destination"`
					State       string `json:"state"`
				} `json:"destinations"`
			} `json:"request"`
		} `json:"items"`
	}
	eventually(t, "both destinations to answer", func() bool {
		getJSON(t, proxy.api.URL+"/api/v1/captures/tail-traces/items", &page)
		return len(page.Items) == 2 && page.Items[0].Request.Status == "ok"
	})
	r := page.Items[0].Request
	if len(r.Destinations) != 2 || r.Headers["authorization"] != "<redacted>" {
		t.Errorf("request %+v", r)
	}

	// The HTTP receiver accepts OTLP/JSON and answers in JSON.
	body := `{"resourceLogs":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"cart"}}]},
	  "scopeLogs":[{"logRecords":[{"severityNumber":17,"body":{"stringValue":"oops"},"traceId":"0102030405060708090a0b0c0d0e0f10"}]}]}]}`
	res, err := http.Post("http://"+proxy.httpAddr+"/v1/logs", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	rb, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("http/json: %d %s", res.StatusCode, rb)
	}
	eventually(t, "log at backend", func() bool { return backend.p.Stats.Get(model.Logs).Summary().Items == 2 })
	var logs struct {
		Items []struct {
			TraceID string `json:"trace_id"`
			Error   bool   `json:"error"`
		} `json:"items"`
	}
	eventually(t, "the error log in the tail", func() bool {
		getJSON(t, proxy.api.URL+"/api/v1/captures/tail-logs/items?errors=1", &logs)
		return len(logs.Items) > 0
	})
	if len(logs.Items) != 1 || logs.Items[0].TraceID != "0102030405060708090a0b0c0d0e0f10" {
		t.Errorf("captured log %+v", logs.Items)
	}
	// A time window after now finds nothing; a bad time is a bad request.
	getJSON(t, proxy.api.URL+"/api/v1/captures/tail-logs/items?from=2999-01-01T00:00:00Z", &logs)
	if len(logs.Items) != 0 {
		t.Errorf("from in the future: %d items", len(logs.Items))
	}
	bad, err := http.Get(proxy.api.URL + "/api/v1/captures/tail-logs/items?to=yesterday")
	if err != nil {
		t.Fatal(err)
	}
	bad.Body.Close()
	if bad.StatusCode != http.StatusBadRequest {
		t.Errorf("bad to: status %d, want 400", bad.StatusCode)
	}
}

// In primary mode the client gets the primary backend's answer.
func TestPrimaryAnswerPassedBack(t *testing.T) {
	// A fake HTTP backend that rejects with 400, or answers partial success.
	mode := "bad"
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if mode == "bad" {
			http.Error(w, "attribute too long", http.StatusBadRequest)
			return
		}
		b, _ := proto.Marshal(&coltracepb.ExportTraceServiceResponse{PartialSuccess: &coltracepb.ExportTracePartialSuccess{RejectedSpans: 1, ErrorMessage: "span too old"}})
		w.Header().Set("Content-Type", "application/x-protobuf")
		_, _ = w.Write(b)
	}))
	defer fake.Close()
	d := httpDest("fake", fake.URL)
	d.Primary = true
	proxy := start(t, "primary", d)

	_, err := exportTraces(t, proxy.grpcAddr, sampleTraces())
	if status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "attribute too long") {
		t.Errorf("gRPC client got %v, want InvalidArgument with the backend's message", err)
	}
	b, _ := proto.Marshal(sampleTraces())
	res, err := http.Post("http://"+proxy.httpAddr+"/v1/traces", "application/x-protobuf", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("HTTP client got %d, want 400", res.StatusCode)
	}

	mode = "partial"
	resp, err := exportTraces(t, proxy.grpcAddr, sampleTraces())
	if err != nil || resp.GetPartialSuccess().GetRejectedSpans() != 1 || resp.GetPartialSuccess().GetErrorMessage() != "span too old" {
		t.Errorf("partial success not passed back: %v %v", resp, err)
	}
	dests := proxy.p.Forward.List()
	if dests[0].FailedReqs != 2 || dests[0].RejectedItems != 1 {
		t.Errorf("destination stats %+v", dests[0])
	}
}

// A dead primary gives the client a retryable error; async mode does not.
func TestDeadPrimary(t *testing.T) {
	proxy := start(t, "primary", grpcDest("dead", "127.0.0.1:1"))
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); status.Code(err) != codes.Unavailable {
		t.Errorf("got %v, want Unavailable", err)
	}
	if err := proxy.p.Forward.SetMode("async"); err != nil {
		t.Fatal(err)
	}
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Errorf("async mode should answer OK, got %v", err)
	}
}

// Requests with the resend marker are forwarded but not captured.
func TestMarkerNotCaptured(t *testing.T) {
	backend := start(t, "async")
	proxy := start(t, "primary", grpcDest("b", backend.grpcAddr))
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces(), forwarder.MarkerHeader, "1"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "backend", func() bool { return backend.p.Stats.Get(model.Traces).Summary().Items == 2 })
	eventually(t, "proxy stats", func() bool { return proxy.p.Stats.Get(model.Traces).Summary().Items == 2 })
	if n := tailOf(t, proxy.p.Captures, model.Traces).Info().Buffered; n != 0 {
		t.Errorf("marked request captured %d items at the proxy", n)
	}
	if n := tailOf(t, backend.p.Captures, model.Traces).Info().Buffered; n != 0 {
		t.Errorf("marker not passed on: backend captured %d items", n)
	}
}

// The REST API: captures, destinations, receivers, composer, resend, metrics.
func TestAPI(t *testing.T) {
	backend := start(t, "async")
	proxy := start(t, "primary", grpcDest("backend", backend.grpcAddr))
	base := proxy.api.URL + "/api/v1"

	// A capture for error spans only.
	code, out := postJSON(t, base+"/captures", capture.Definition{
		ID: "err", Name: "errors", Signal: model.Traces,
		Match: []capture.Rule{{Field: "status.code", Op: "eq", Value: "ERROR"}},
	})
	if code != 200 {
		t.Fatalf("create capture: %d %s", code, out)
	}
	if code, _ := postJSON(t, base+"/captures", capture.Definition{Signal: model.Traces, Match: []capture.Rule{{Field: "bogus"}}}); code != 400 {
		t.Errorf("bad capture accepted: %d", code)
	}
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Fatal(err)
	}
	var page struct {
		Items []struct {
			Seq  uint64 `json:"seq"`
			Name string `json:"name"`
		} `json:"items"`
	}
	eventually(t, "captured error span", func() bool {
		getJSON(t, base+"/captures/err/items", &page)
		return len(page.Items) == 1
	})
	if page.Items[0].Name != "GET /pay" {
		t.Errorf("captured %+v", page.Items)
	}

	testResend(t, base, backend, page.Items[0].Seq)
	testComposeViaProxy(t, base, proxy)
	testReceiverSwitch(t, base, proxy)
	testMetricsAndDisable(t, base, proxy, backend)
}

func testResend(t *testing.T, base string, backend *node, seq uint64) {
	t.Helper()
	// Edit and resend: build the request from the captured item...
	code, out := postJSON(t, base+"/compose/from-capture", map[string]any{"capture": "err", "seqs": []uint64{seq}})
	if code != 200 {
		t.Fatalf("from-capture: %d %s", code, out)
	}
	var built struct {
		OTLP  string `json:"otlp"`
		Items int    `json:"items"`
	}
	_ = json.Unmarshal(out, &built)
	if built.Items != 1 || !strings.Contains(built.OTLP, `"GET /pay"`) {
		t.Fatalf("built %+v", built)
	}
	// ...change it and send it straight to the backend.
	edited := strings.Replace(built.OTLP, `"GET /pay"`, `"GET /pay-edited"`, 1)
	code, out = postJSON(t, base+"/compose/send", compose.SendRequest{
		Signal: model.Traces, OTLP: edited, Origin: "resend",
		Edits: compose.Edits{ShiftToNow: true, NewIDs: true}, Route: "direct", Target: compose.Target{Destination: "backend"},
	})
	if code != 200 {
		t.Fatalf("send: %d %s", code, out)
	}
	var res compose.Result
	_ = json.Unmarshal(out, &res)
	if len(res.Attempts) != 1 || res.Attempts[0].State != "ok" || !strings.HasPrefix(res.Reproduce, "grpcurl -plaintext") {
		t.Errorf("send result %+v", res)
	}
	// The backend got it, but did not capture it (marker header).
	eventually(t, "resend at backend", func() bool { return backend.p.Stats.Get(model.Traces).Summary().Items == 3 })
}

func testComposeViaProxy(t *testing.T, base string, proxy *node) {
	t.Helper()
	// Composer template through the proxy: counted and captured there.
	var tpl struct {
		OTLP string `json:"otlp"`
	}
	getJSON(t, base+"/compose/template?signal=logs", &tpl)
	code, out := postJSON(t, base+"/compose/send", compose.SendRequest{Signal: model.Logs, OTLP: tpl.OTLP, Route: "proxy", Repeat: 2})
	if code != 200 {
		t.Fatalf("send via proxy: %d %s", code, out)
	}
	var res compose.Result
	_ = json.Unmarshal(out, &res)
	if len(res.Attempts) != 2 || res.Attempts[1].State != "ok" || res.Attempts[1].RequestID == 0 {
		t.Errorf("proxy send %+v", res.Attempts)
	}
	eventually(t, "proxy counted the 2 composed logs", func() bool { return proxy.p.Stats.Get(model.Logs).Summary().Items == 2 })
	// Invalid JSON is reported.
	if code, _ := postJSON(t, base+"/compose/send", compose.SendRequest{Signal: model.Logs, OTLP: `{"resourceLogs": 1}`, Route: "proxy"}); code != 400 {
		t.Errorf("invalid OTLP accepted: %d", code)
	}
}

func testReceiverSwitch(t *testing.T, base string, proxy *node) {
	t.Helper()
	// The address comes from the config file: a receiver can only be
	// switched off and on.
	if code, _ := putJSON(t, base+"/receivers/http", map[string]any{"listen": "127.0.0.1:1"}); code != http.StatusForbidden {
		t.Errorf("a receiver moved at runtime: %d", code)
	}
	// The other settings can change.
	if code, out := putJSON(t, base+"/receivers/http", map[string]any{"listen": "127.0.0.1:0", "max_request_size": "3MiB"}); code != http.StatusOK ||
		proxy.recv.Config("http").MaxRequestSize != 3<<20 {
		t.Errorf("max request size: %d %s", code, out)
	}
	// A bad item seq has a clear message.
	r, err := http.Get(base + "/captures/tail-logs/items/abc")
	if err != nil {
		t.Fatal(err)
	}
	msg, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest || !strings.Contains(string(msg), "positive number") {
		t.Errorf("bad seq: %d %s", r.StatusCode, msg)
	}
	// A body without the address keeps the address.
	if code, out := putJSON(t, base+"/receivers/http", map[string]any{"max_request_size": "3MiB"}); code != http.StatusOK {
		t.Errorf("no listen in the body: %d %s", code, out)
	}
	// CORS can change; a bad CORS is refused.
	cors := map[string]any{"listen": "127.0.0.1:0", "max_request_size": "3MiB", "cors": map[string]any{"allowed_origins": []string{"*"}}}
	if code, out := putJSON(t, base+"/receivers/http", cors); code != http.StatusOK || proxy.recv.Config("http").CORS == nil {
		t.Errorf("cors: %d %s", code, out)
	}
	bad := map[string]any{"listen": "127.0.0.1:0", "cors": map[string]any{"allowed_origins": []string{}}}
	if code, _ := putJSON(t, base+"/receivers/http", bad); code != http.StatusBadRequest {
		t.Errorf("empty cors origins: %d", code)
	}
	if code, _ := putJSON(t, base+"/receivers/http", map[string]any{"listen": "127.0.0.1:0", "max_request_size": "3MiB"}); code != http.StatusOK {
		t.Errorf("remove cors: %d", code)
	}
	b, _ := proto.Marshal(testutil.Logs("svc", logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "hi"))
	post := func() error {
		r, err := http.Post("http://"+proxy.recv.Status()[1].Address+"/v1/logs", "application/x-protobuf", bytes.NewReader(b))
		if err == nil {
			r.Body.Close()
		}
		return err
	}
	if code, out := postJSON(t, base+"/receivers/http/disable", nil); code != http.StatusOK {
		t.Fatalf("disable receiver: %d %s", code, out)
	}
	if post() == nil {
		t.Error("the disabled receiver still accepts data")
	}
	if code, out := postJSON(t, base+"/receivers/http/enable", nil); code != http.StatusOK {
		t.Fatalf("enable receiver: %d %s", code, out)
	}
	if l := proxy.recv.Config("http").Listen; l != "127.0.0.1:0" {
		t.Errorf("receiver config changed to %s", l)
	}
	if err := post(); err != nil {
		t.Errorf("post to the enabled receiver: %v", err)
	}
}

func testMetricsAndDisable(t *testing.T, base string, proxy, backend *node) {
	t.Helper()
	// Prometheus metrics.
	mres, err := http.Get(proxy.api.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	mb, _ := io.ReadAll(mres.Body)
	mres.Body.Close()
	for _, want := range []string{
		`otel_swissknife_received_items_total{signal="traces"} 2`,
		`otel_swissknife_destination_sent_requests_total{destination="backend",protocol="grpc"}`,
		`otel_swissknife_capture_matched_total{capture="err",signal="traces"} 1`,
	} {
		if !strings.Contains(string(mb), want) {
			t.Errorf("/metrics lacks %s", want)
		}
	}

	// Disable the destination: nothing more goes out.
	if code, out := postJSON(t, base+"/destinations/backend/disable", nil); code != 200 {
		t.Fatalf("disable: %d %s", code, out)
	}
	before := backend.p.Stats.Get(model.Traces).Summary().Items
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if after := backend.p.Stats.Get(model.Traces).Summary().Items; after != before {
		t.Errorf("disabled destination still received data (%d -> %d)", before, after)
	}

	// UI is not wired in this test server, but the config export works.
	cres, err := http.Get(base + "/config")
	if err != nil {
		t.Fatal(err)
	}
	cb, _ := io.ReadAll(cres.Body)
	cres.Body.Close()
	if !strings.Contains(string(cb), "name: backend") || !strings.Contains(string(cb), "name: errors") {
		t.Errorf("config export:\n%s", cb)
	}
}

// tailOf is the live tail of a signal.
func tailOf(tb testing.TB, m *capture.Manager, sig model.Signal) *capture.Session {
	tb.Helper()
	s, err := m.Session(capture.TailID(sig))
	if err != nil {
		tb.Fatal(err)
	}
	return s
}

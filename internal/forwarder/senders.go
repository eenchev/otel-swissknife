package forwarder

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	colprofilespb "go.opentelemetry.io/proto/otlp/collector/profiles/v1development"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	spb "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/compression"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpgrpc"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
)

func newResponse(s model.Signal) proto.Message {
	switch s {
	case model.Traces:
		return &coltracepb.ExportTraceServiceResponse{}
	case model.Metrics:
		return &colmetricspb.ExportMetricsServiceResponse{}
	case model.Profiles:
		return &colprofilespb.ExportProfilesServiceResponse{}
	default:
		return &collogspb.ExportLogsServiceResponse{}
	}
}

// partial extracts the partial-success info of an export response.
func partial(m proto.Message) (rejected int64, message string) {
	switch r := m.(type) {
	case *coltracepb.ExportTraceServiceResponse:
		return r.GetPartialSuccess().GetRejectedSpans(), r.GetPartialSuccess().GetErrorMessage()
	case *colmetricspb.ExportMetricsServiceResponse:
		return r.GetPartialSuccess().GetRejectedDataPoints(), r.GetPartialSuccess().GetErrorMessage()
	case *collogspb.ExportLogsServiceResponse:
		return r.GetPartialSuccess().GetRejectedLogRecords(), r.GetPartialSuccess().GetErrorMessage()
	case *colprofilespb.ExportProfilesServiceResponse:
		return r.GetPartialSuccess().GetRejectedProfiles(), r.GetPartialSuccess().GetErrorMessage()
	}
	return 0, ""
}

func okOutcome(resp proto.Message) Outcome {
	rej, msg := partial(resp)
	out := Outcome{Result: flow.Result{State: flow.StateOK, Rejected: rej}, ErrorMessage: msg}
	if rej > 0 || msg != "" {
		out.State = flow.StatePartial
		out.Error = msg
	}
	return out
}

// outgoingHeaders merges configured headers with the inbound headers that
// the destination forwards.
func outgoingHeaders(cfg config.Destination, in map[string][]string) map[string][]string {
	h := map[string][]string{}
	for _, k := range cfg.ForwardHeaders {
		if v, ok := in[strings.ToLower(k)]; ok {
			h[strings.ToLower(k)] = v
		}
	}
	for k, v := range cfg.Headers {
		h[strings.ToLower(k)] = []string{v}
	}
	// Always pass the resend marker on, so a loop back into the proxy is
	// recognised.
	if v, ok := in[MarkerHeader]; ok {
		h[MarkerHeader] = v
	}
	return h
}

// --- gRPC ---

type grpcSender struct {
	cfg  config.Destination
	conn *grpc.ClientConn
}

func newGRPCSender(cfg config.Destination) (*grpcSender, error) {
	conn, err := dialGRPC(cfg)
	if err != nil {
		return nil, err
	}
	return &grpcSender{cfg: cfg, conn: conn}, nil
}

// dialGRPC connects to a gRPC destination. An http:// or https:// scheme
// in the endpoint chooses plaintext or TLS.
func dialGRPC(cfg config.Destination) (*grpc.ClientConn, error) {
	target := cfg.Endpoint
	useTLS := !cfg.TLS.Insecure
	if u, err := url.Parse(target); err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https") {
		target = u.Host
		useTLS = u.Scheme == "https" && !cfg.TLS.Insecure
	}
	var creds credentials.TransportCredentials
	if useTLS {
		tc, err := cfg.TLS.ClientConfig()
		if err != nil {
			return nil, err
		}
		creds = credentials.NewTLS(tc)
	} else {
		creds = insecure.NewCredentials()
	}
	return grpc.NewClient(target,
		grpc.WithTransportCredentials(creds),
		grpc.WithDefaultCallOptions(grpc.ForceCodec(otlpgrpc.Codec{})))
}

// compressOpts are the call options of the destination's compression.
func compressOpts(cfg config.Destination) []grpc.CallOption {
	if c := cfg.Compression; c != "" && c != compression.None {
		return []grpc.CallOption{grpc.UseCompressor(c)}
	}
	return nil
}

func (g *grpcSender) send(ctx context.Context, p *Payload) Outcome {
	md := metadata.MD{}
	for k, v := range outgoingHeaders(g.cfg, p.Headers) {
		md[k] = v
	}
	ctx = metadata.NewOutgoingContext(ctx, md)
	opts := compressOpts(g.cfg)
	raw, err := p.protobuf()
	if err != nil {
		return grpcFailure(fmt.Errorf("encode: %w", err))
	}
	req := &otlpgrpc.Frame{Data: raw}
	resp := newResponse(p.Signal)
	err = g.conn.Invoke(ctx, otlpgrpc.Method(p.Signal), req, resp, opts...)
	if err == nil {
		out := okOutcome(resp)
		out.GRPCCode = int(codes.OK)
		return out
	}
	return grpcFailure(err)
}

// grpcFailure is the outcome of a failed gRPC call.
func grpcFailure(err error) Outcome {
	st, _ := status.FromError(err)
	out := Outcome{
		Result:       flow.Result{State: flow.StateError, Error: st.Message(), Code: st.Code().String()},
		GRPCCode:     int(st.Code()),
		ErrorMessage: st.Message(),
	}
	out.RetryAfter = grpcRetryDelay(st)
	out.Retryable = grpcRetryable(st.Code(), out.RetryAfter > 0)
	return out
}

// grpcRetryable follows the OTLP spec (otlp.md, "Failures"): these codes
// are retryable. RESOURCE_EXHAUSTED is retryable only when the server
// gives RetryInfo, which tells that it can recover; without it, a retry
// does not help (for example, a message over the size limit).
func grpcRetryable(c codes.Code, hasRetryInfo bool) bool {
	switch c {
	case codes.Canceled, codes.DeadlineExceeded, codes.Aborted, codes.OutOfRange, codes.Unavailable, codes.DataLoss:
		return true
	case codes.ResourceExhausted:
		return hasRetryInfo
	default:
		return false
	}
}

// grpcRetryDelay is the RetryInfo delay of a gRPC status (OTLP throttling),
// or 0.
func grpcRetryDelay(st *status.Status) time.Duration {
	for _, d := range st.Details() {
		if ri, ok := d.(*errdetails.RetryInfo); ok && ri.GetRetryDelay() != nil {
			return max(ri.GetRetryDelay().AsDuration(), 0)
		}
	}
	return 0
}

func (g *grpcSender) close() error { return g.conn.Close() }

// --- HTTP ---

type httpSender struct {
	cfg    config.Destination
	base   *url.URL
	client *http.Client
}

func newHTTPSender(cfg config.Destination) (*httpSender, error) {
	raw := cfg.Endpoint
	if !strings.Contains(raw, "://") {
		if cfg.TLS.Insecure {
			raw = "http://" + raw
		} else {
			raw = "https://" + raw
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("bad endpoint %q", cfg.Endpoint)
	}
	tc, err := cfg.TLS.ClientConfig()
	if err != nil {
		return nil, err
	}
	tr, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, errors.New("default HTTP transport is not an *http.Transport")
	}
	tr = tr.Clone()
	tr.TLSClientConfig = tc
	tr.MaxIdleConnsPerHost = cfg.Queue.Workers * 2
	return &httpSender{cfg: cfg, base: u, client: &http.Client{Transport: tr, CheckRedirect: keepMethod}}, nil
}

// keepMethod stops a redirect that makes the POST a GET (301, 302, 303):
// the data would be lost, and the answer of, for example, a login page
// would look like a success. The redirect is then the answer.
func keepMethod(req *http.Request, via []*http.Request) error {
	if req.Method != http.MethodPost || len(via) >= 10 {
		return http.ErrUseLastResponse
	}
	return nil
}

// urlFor appends the signal path (/v1/<signal>, /v1development/profiles)
// to the base path, like OTEL_EXPORTER_OTLP_ENDPOINT. A base that already
// ends in that path is used as-is.
func (h *httpSender) urlFor(s model.Signal) string {
	u := *h.base
	suffix := s.HTTPPath()
	if !strings.HasSuffix(u.Path, suffix) {
		u.Path = strings.TrimSuffix(u.Path, "/") + suffix
	}
	return u.String()
}

func (h *httpSender) send(ctx context.Context, p *Payload) Outcome {
	req, err := h.request(ctx, p)
	if err != nil {
		return Outcome{Result: flow.Result{State: flow.StateError, Error: err.Error()}, GRPCCode: -1}
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return Outcome{
			Result: flow.Result{State: flow.StateError, Error: err.Error()}, GRPCCode: -1, Retryable: true,
			ErrorMessage: err.Error(),
		}
	}
	defer func() { _ = resp.Body.Close() }()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	ctype := resp.Header.Get("Content-Type")
	var out Outcome
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		r := newResponse(p.Signal)
		if len(rb) > 0 && strings.Contains(ctype, "json") {
			_ = otlpjson.Unmarshal(rb, r)
		} else if len(rb) > 0 {
			_ = proto.Unmarshal(rb, r)
		}
		out = okOutcome(r)
	} else {
		out = httpFailure(resp, rb, ctype)
	}
	out.GRPCCode, out.HTTPStatus, out.Body, out.ContentType = -1, resp.StatusCode, rb, ctype
	out.Code = strconv.Itoa(resp.StatusCode)
	return out
}

// request encodes p for the destination's protocol and compression.
func (h *httpSender) request(ctx context.Context, p *Payload) (*http.Request, error) {
	var body []byte
	var err error
	ctype := "application/x-protobuf"
	switch h.cfg.Protocol {
	case "http/json":
		ctype = "application/json"
		body, err = otlpjson.Marshal(p.message())
	default:
		body, err = p.protobuf()
	}
	if err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}
	if body, err = compression.Encode(h.cfg.Compression, body); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.urlFor(p.Signal), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, vs := range outgoingHeaders(h.cfg, p.Headers) {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	req.Header.Set("Content-Type", ctype)
	if c := h.cfg.Compression; c != "" && c != compression.None {
		req.Header.Set("Content-Encoding", c)
	}
	req.Header.Set("User-Agent", "otel-swissknife")
	return req, nil
}

func httpFailure(resp *http.Response, body []byte, ctype string) Outcome {
	msg := httpErrorMessage(body, ctype)
	if to := resp.Header.Get("Location"); to != "" && resp.StatusCode < 400 {
		msg = "redirect to " + to
	}
	out := Outcome{
		Result:       flow.Result{State: flow.StateError, Error: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, msg)},
		ErrorMessage: msg,
	}
	switch resp.StatusCode {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		out.Retryable = true
		out.RetryAfter = retryAfter(resp.Header.Get("Retry-After"))
	}
	return out
}

func httpErrorMessage(b []byte, ctype string) string {
	if strings.Contains(ctype, "protobuf") {
		var st spb.Status
		if proto.Unmarshal(b, &st) == nil && st.GetMessage() != "" {
			return st.GetMessage()
		}
	}
	s := strings.TrimSpace(string(b))
	if len(s) > 500 {
		s = strings.ToValidUTF8(s[:500], "") + "…"
	}
	if s == "" {
		s = "(empty body)"
	}
	return s
}

func retryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if n, err := strconv.Atoi(v); err == nil {
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return time.Until(t)
	}
	return 0
}

func (h *httpSender) close() error {
	h.client.CloseIdleConnections()
	return nil
}

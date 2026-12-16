package forwarder

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	spb "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	grpcgzip "google.golang.org/grpc/encoding/gzip"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpgrpc"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
)

func tlsConfig(t config.TLS) (*tls.Config, error) {
	c := &tls.Config{InsecureSkipVerify: t.InsecureSkipVerify} //nolint:gosec // user opt-in
	if t.CAFile != "" {
		pem, err := os.ReadFile(t.CAFile)
		if err != nil {
			return nil, err
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("no certificates in %s", t.CAFile)
		}
		c.RootCAs = pool
	}
	if t.CertFile != "" || t.KeyFile != "" {
		cert, err := tls.LoadX509KeyPair(t.CertFile, t.KeyFile)
		if err != nil {
			return nil, err
		}
		c.Certificates = []tls.Certificate{cert}
	}
	return c, nil
}

func newResponse(s model.Signal) proto.Message {
	switch s {
	case model.Traces:
		return &coltracepb.ExportTraceServiceResponse{}
	case model.Metrics:
		return &colmetricspb.ExportMetricsServiceResponse{}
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
	target := cfg.Endpoint
	useTLS := !cfg.TLS.Insecure
	if u, err := url.Parse(target); err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https") {
		target = u.Host
		useTLS = u.Scheme == "https" && !cfg.TLS.Insecure
	}
	var creds credentials.TransportCredentials
	if useTLS {
		tc, err := tlsConfig(cfg.TLS)
		if err != nil {
			return nil, err
		}
		creds = credentials.NewTLS(tc)
	} else {
		creds = insecure.NewCredentials()
	}
	conn, err := grpc.NewClient(target,
		grpc.WithTransportCredentials(creds),
		grpc.WithDefaultCallOptions(grpc.ForceCodec(otlpgrpc.Codec{})))
	if err != nil {
		return nil, err
	}
	return &grpcSender{cfg: cfg, conn: conn}, nil
}

func (g *grpcSender) send(ctx context.Context, p *Payload) Outcome {
	md := metadata.MD{}
	for k, v := range outgoingHeaders(g.cfg, p.Headers) {
		md[k] = v
	}
	ctx = metadata.NewOutgoingContext(ctx, md)
	var opts []grpc.CallOption
	if g.cfg.Compression == "gzip" {
		opts = append(opts, grpc.UseCompressor(grpcgzip.Name))
	}
	var req any = p.Msg
	if p.Raw != nil {
		req = &otlpgrpc.Frame{Data: p.Raw}
	}
	resp := newResponse(p.Signal)
	err := g.conn.Invoke(ctx, otlpgrpc.Method(p.Signal), req, resp, opts...)
	if err == nil {
		out := okOutcome(resp)
		out.GRPCCode = int(codes.OK)
		return out
	}
	st, _ := status.FromError(err)
	out := Outcome{
		Result:       flow.Result{State: flow.StateError, Error: st.Message(), Code: st.Code().String()},
		GRPCCode:     int(st.Code()),
		ErrorMessage: st.Message(),
	}
	switch st.Code() {
	case codes.Unavailable, codes.ResourceExhausted, codes.DeadlineExceeded, codes.Aborted,
		codes.Canceled, codes.OutOfRange, codes.DataLoss:
		out.Retryable = true
	default:
	}
	return out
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
	tc, err := tlsConfig(cfg.TLS)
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
	return &httpSender{cfg: cfg, base: u, client: &http.Client{Transport: tr}}, nil
}

// urlFor appends /v1/<signal> to the base path, like
// OTEL_EXPORTER_OTLP_ENDPOINT. A base that already ends in /v1/<signal>
// is used as-is.
func (h *httpSender) urlFor(s model.Signal) string {
	u := *h.base
	suffix := "/v1/" + string(s)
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
	switch {
	case h.cfg.Protocol == "http/json":
		ctype = "application/json"
		body, err = otlpjson.Marshal(p.Msg)
	case p.Raw != nil:
		body = p.Raw
	default:
		body, err = proto.Marshal(p.Msg)
	}
	if err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}
	if h.cfg.Compression == "gzip" {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		_, _ = zw.Write(body)
		_ = zw.Close()
		body = buf.Bytes()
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
	if h.cfg.Compression == "gzip" {
		req.Header.Set("Content-Encoding", "gzip")
	}
	req.Header.Set("User-Agent", "otel-swissknife")
	return req, nil
}

func httpFailure(resp *http.Response, body []byte, ctype string) Outcome {
	msg := httpErrorMessage(body, ctype)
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
		s = s[:500] + "…"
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

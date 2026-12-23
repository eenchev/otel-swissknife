package receiver

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	spb "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/compression"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

func (r *Receivers) httpHandler(maxBytes int64) http.Handler {
	mux := http.NewServeMux()
	for _, s := range model.AllSignals {
		sig := s
		mux.HandleFunc(sig.HTTPPath(), func(w http.ResponseWriter, req *http.Request) {
			r.httpExport(w, req, sig, maxBytes)
		})
	}
	for _, b := range bridges {
		mux.HandleFunc(b.path, func(w http.ResponseWriter, req *http.Request) {
			r.bridgeExport(w, req, b, maxBytes)
		})
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "otel-swissknife OTLP/HTTP receiver: POST to /v1/traces, /v1/metrics, /v1/logs or "+
			"/v1development/profiles, "+
			"or Zipkin /api/v2/spans, Jaeger /api/traces, Prometheus remote write /api/v1/write", http.StatusNotFound)
	})
	return mux
}

func (r *Receivers) httpExport(w http.ResponseWriter, req *http.Request, sig model.Signal, maxBytes int64) {
	ct, _, _ := mime.ParseMediaType(req.Header.Get("Content-Type"))
	isJSON := ct == "application/json"
	if req.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeStatus(w, isJSON, http.StatusMethodNotAllowed, "use POST")
		return
	}
	if !isJSON && ct != "application/x-protobuf" && ct != "application/protobuf" {
		writeStatus(w, false, http.StatusUnsupportedMediaType, fmt.Sprintf("unsupported content type %q", ct))
		return
	}
	transport := "http/protobuf"
	if isJSON {
		transport = "http/json"
	}
	data, code, err := readBody(w, req, contentEncoding(req), maxBytes)
	if err != nil {
		r.p.Rejected(sig, transport, bodyReason(code))
		writeStatus(w, isJSON, code, err.Error())
		return
	}
	msg := model.NewRequest(sig)
	var raw []byte
	if isJSON {
		err = otlpjson.Unmarshal(data, msg)
	} else {
		err = model.Unmarshal(data, msg)
		raw = data
	}
	if err != nil {
		r.p.Rejected(sig, transport, stats.ReasonDecode)
		writeStatus(w, isJSON, http.StatusBadRequest, fmt.Sprintf("decode %s: %v", sig, err))
		return
	}
	headers := lowerHeaders(req.Header)
	marker, marked := headers[forwarder.MarkerHeader]
	in := &intake{sig: sig, msg: msg, raw: raw, meta: pipeline.Meta{
		Transport: transport, Peer: req.RemoteAddr, UserAgent: req.UserAgent(), Headers: headers, Size: len(data),
		NoCapture: marked, SelfTelemetry: marked && len(marker) > 0 && marker[0] == "self",
	}}
	enc := ingest.EncodingProtobuf
	if isJSON {
		enc = ingest.EncodingJSON
	}
	in.ev = ingest.Event{
		Protocol: ingest.ProtocolOTLP, Transport: ingest.TransportHTTP, Encoding: enc,
		Raw: httpRaw(req, data, contentEncoding(req)),
	}
	reply, err := r.ingest(req.Context(), in)
	if err != nil {
		code, text := ingestHTTPError(w, err)
		writeStatus(w, isJSON, code, text)
		return
	}
	out, err := wait(req.Context(), reply)
	if err != nil && !errors.Is(err, errNoPrimary) {
		return // client went away
	}
	writeOutcome(w, isJSON, sig, out)
}

// lowerHeaders copies the headers with lower-case names.
func lowerHeaders(h http.Header) map[string][]string {
	out := make(map[string][]string, len(h))
	for k, v := range h {
		out[strings.ToLower(k)] = v
	}
	return out
}

func contentEncoding(req *http.Request) string {
	return strings.ToLower(req.Header.Get("Content-Encoding"))
}

// httpRaw is the raw payload of an HTTP request: the body after the
// encoding enc is removed, with the content type and encoding.
func httpRaw(req *http.Request, body []byte, enc string) *ingest.Raw {
	return &ingest.Raw{
		Data: body, ContentType: req.Header.Get("Content-Type"), ContentEncoding: req.Header.Get("Content-Encoding"),
		Decoded: enc != "" && enc != "identity", Boundary: ingest.BoundaryHTTPBody,
	}
}

var errTooLarge = errors.New("request too large")

// readBody reads the body with the encoding enc (plain, gzip, zstd or snappy),
// at most maxBytes after decompression. On error it also returns the HTTP status to answer.
func readBody(
	w http.ResponseWriter, req *http.Request, enc string, maxBytes int64,
) (data []byte, status int, err error) {
	body := http.MaxBytesReader(w, req.Body, maxBytes)
	if enc == "" || enc == "identity" {
		data, err = readSized(body, req.ContentLength, maxBytes)
	} else {
		data, err = compression.Decode(enc, body, maxBytes)
	}
	if errors.Is(err, compression.ErrUnsupported) {
		return nil, http.StatusUnsupportedMediaType, err
	}
	if err == nil && int64(len(data)) > maxBytes {
		err = errTooLarge
	}
	var mbe *http.MaxBytesError
	switch {
	case err == nil:
		return data, http.StatusOK, nil
	case errors.As(err, &mbe) || errors.Is(err, errTooLarge):
		return nil, http.StatusRequestEntityTooLarge, err
	}
	return nil, http.StatusBadRequest, err
}

// maxRoom is the most memory that a request gets before its bytes come.
const maxRoom = 4 << 20

// readSized reads r, at most limit+1 bytes. With size, the length that the
// client told (-1: none), a large body is not copied while it grows.
func readSized(r io.Reader, size, limit int64) ([]byte, error) {
	buf := bytes.NewBuffer(make([]byte, 0, min(max(size, 0), limit, maxRoom)+bytes.MinRead))
	_, err := buf.ReadFrom(io.LimitReader(r, limit+1))
	return buf.Bytes(), err
}

// writeOutcome answers the client with the primary backend's outcome
// (nil when nobody is primary).
func writeOutcome(w http.ResponseWriter, isJSON bool, sig model.Signal, out *forwarder.Outcome) {
	if out == nil || out.State == flow.StateOK || out.State == flow.StatePartial {
		writeMessage(w, isJSON, http.StatusOK, newResponse(sig, out))
		return
	}
	code, text := httpError(out)
	if out.RetryAfter > 0 {
		w.Header().Set("Retry-After", retryAfterHeader(out.RetryAfter))
	}
	writeStatus(w, isJSON, code, text)
}

// retryAfterHeader is the Retry-After value of a delay: whole seconds,
// rounded up, so a short delay does not become "0".
func retryAfterHeader(d time.Duration) string {
	return strconv.Itoa(int((d + time.Second - 1) / time.Second))
}

// httpError maps a failed primary outcome to the HTTP status the client
// gets: the backend's own status for HTTP backends, mapped for gRPC ones
// (per the OTLP spec's retryable codes).
func httpError(o *forwarder.Outcome) (status int, message string) {
	msg := o.ErrorMessage
	if msg == "" {
		msg = o.Error
	}
	if o.HTTPStatus >= 400 {
		return o.HTTPStatus, msg
	}
	switch grpcCode(o.GRPCCode) {
	case codes.InvalidArgument:
		return http.StatusBadRequest, msg
	case codes.Unauthenticated:
		return http.StatusUnauthorized, msg
	case codes.PermissionDenied:
		return http.StatusForbidden, msg
	case codes.ResourceExhausted:
		return http.StatusTooManyRequests, msg
	case codes.Unimplemented:
		return http.StatusNotFound, msg
	case codes.DeadlineExceeded:
		return http.StatusGatewayTimeout, msg
	case codes.Unavailable, codes.Aborted, codes.Canceled, codes.OutOfRange, codes.DataLoss:
		// OTLP/gRPC lets the client retry all of these.
		return http.StatusServiceUnavailable, msg
	default:
		if o.GRPCCode < 0 { // network error or dropped
			return http.StatusServiceUnavailable, msg
		}
		return http.StatusInternalServerError, msg
	}
}

func writeMessage(w http.ResponseWriter, isJSON bool, code int, m proto.Message) {
	var b []byte
	var err error
	if isJSON {
		w.Header().Set("Content-Type", "application/json")
		b, err = otlpjson.Marshal(m)
	} else {
		w.Header().Set("Content-Type", "application/x-protobuf")
		b, err = proto.Marshal(m)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(code)
	_, _ = w.Write(b)
}

// writeStatus answers with a google.rpc.Status. The text of a backend can
// have bytes that are not UTF-8, which protobuf and JSON refuse.
func writeStatus(w http.ResponseWriter, isJSON bool, code int, msg string) {
	msg = strings.ToValidUTF8(msg, "\uFFFD")
	writeMessage(w, isJSON, code, &spb.Status{Code: statusCode(grpcCodeFor(code)), Message: msg})
}

func grpcCodeFor(httpCode int) codes.Code {
	switch httpCode {
	case 400, 413, 415:
		return codes.InvalidArgument
	case 401:
		return codes.Unauthenticated
	case 403:
		return codes.PermissionDenied
	case 404:
		return codes.NotFound
	case 405:
		return codes.Unimplemented
	case 429:
		return codes.ResourceExhausted
	case 502, 503, 504:
		return codes.Unavailable
	}
	return codes.Unknown
}

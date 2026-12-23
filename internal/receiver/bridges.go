package receiver

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/bridge"
	"github.com/eenchev/otel-swissknife/internal/compression"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// A bridge accepts another protocol on the OTLP/HTTP receiver's port and
// converts it to OTLP.
type bridgeSpec struct {
	path      string
	signal    model.Signal
	transport string
	ok        int // status for success, as the protocol's clients expect
	protocol  string
	// encoding is the wire encoding of a request (ingest.Encoding*).
	encoding func(req *http.Request) string
	// convert may set response headers, which go out on success.
	convert func(body []byte, maxBytes int64, req *http.Request, h http.Header) (proto.Message, error)
}

var bridges = []bridgeSpec{
	{
		path: "/api/v2/spans", signal: model.Traces, transport: "zipkin", ok: http.StatusAccepted,
		protocol: ingest.ProtocolZipkin, encoding: fixed(ingest.EncodingJSON),
		convert: func(b []byte, _ int64, _ *http.Request, _ http.Header) (proto.Message, error) {
			return bridge.Zipkin(b)
		},
	},
	{
		path: "/api/traces", signal: model.Traces, transport: "jaeger", ok: http.StatusAccepted,
		protocol: ingest.ProtocolJaeger, encoding: fixed(ingest.EncodingThriftBinary),
		convert: func(b []byte, _ int64, _ *http.Request, _ http.Header) (proto.Message, error) {
			return bridge.Jaeger(b)
		},
	},
	{
		path: "/api/v1/write", signal: model.Metrics, transport: "prometheus", ok: http.StatusNoContent,
		protocol: ingest.ProtocolPrometheus, convert: remoteWrite,
		encoding: func(req *http.Request) string {
			if strings.Contains(req.Header.Get("Content-Type"), bridge.RemoteWriteV2) {
				return ingest.EncodingRemoteWriteV2
			}
			return ingest.EncodingRemoteWriteV1
		},
	},
}

func fixed(enc string) func(*http.Request) string { return func(*http.Request) string { return enc } }

// remoteWrite takes 1.0 and, by its content type, 2.0; 2.0 answers with
// the counts of what was written.
func remoteWrite(b []byte, limit int64, req *http.Request, h http.Header) (proto.Message, error) {
	v2 := strings.Contains(req.Header.Get("Content-Type"), bridge.RemoteWriteV2)
	msg, st, err := bridge.PrometheusRemoteWrite(b, int(limit), v2)
	if err == nil && v2 {
		h.Set("X-Prometheus-Remote-Write-Samples-Written", strconv.Itoa(st.Samples))
		h.Set("X-Prometheus-Remote-Write-Histograms-Written", strconv.Itoa(st.Histograms))
		h.Set("X-Prometheus-Remote-Write-Exemplars-Written", strconv.Itoa(st.Exemplars))
	}
	return msg, err
}

func (r *Receivers) bridgeExport(w http.ResponseWriter, req *http.Request, b bridgeSpec, maxBytes int64) {
	if req.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	enc := contentEncoding(req)
	if b.protocol == ingest.ProtocolPrometheus && enc == compression.Snappy {
		enc = "" // a remote write is snappy with and without the header: convert decodes it
	}
	data, code, err := readBody(w, req, enc, maxBytes)
	if err != nil {
		r.p.Rejected(b.signal, b.transport, bodyReason(code))
		http.Error(w, err.Error(), code)
		return
	}
	ok := http.Header{}
	msg, err := b.convert(data, maxBytes, req, ok)
	if err != nil {
		r.p.Rejected(b.signal, b.transport, stats.ReasonDecode)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	headers := lowerHeaders(req.Header)
	_, marked := headers[forwarder.MarkerHeader]
	in := &intake{sig: b.signal, msg: msg, meta: pipeline.Meta{
		Transport: b.transport, Peer: req.RemoteAddr, UserAgent: req.UserAgent(), Headers: headers, Size: len(data),
		NoCapture: marked,
	}}
	in.ev = ingest.Event{
		Protocol: b.protocol, Transport: ingest.TransportHTTP, Encoding: b.encoding(req), Raw: httpRaw(req, data, enc),
	}
	reply, err := r.ingest(req.Context(), in)
	if err != nil {
		code, text := ingestHTTPError(w, err)
		http.Error(w, text, code)
		return
	}
	out, err := wait(req.Context(), reply)
	if err != nil && !errors.Is(err, errNoPrimary) {
		return // client went away
	}
	if out == nil || out.State == flow.StateOK || out.State == flow.StatePartial {
		for k, v := range ok {
			w.Header()[k] = v
		}
		w.WriteHeader(b.ok)
		return
	}
	status, text := httpError(out)
	if out.RetryAfter > 0 {
		w.Header().Set("Retry-After", retryAfterHeader(out.RetryAfter))
	}
	http.Error(w, text, status)
}

package receiver

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/bridge"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
)

// A bridge accepts another protocol on the OTLP/HTTP receiver's port and
// converts it to OTLP.
type bridgeSpec struct {
	path      string
	signal    model.Signal
	transport string
	ok        int // status for success, as the protocol's clients expect
	convert   func(body []byte, maxBytes int64) (proto.Message, error)
}

var bridges = []bridgeSpec{
	{
		path: "/api/v2/spans", signal: model.Traces, transport: "zipkin", ok: http.StatusAccepted,
		convert: func(b []byte, _ int64) (proto.Message, error) { return bridge.Zipkin(b) },
	},
	{
		path: "/api/traces", signal: model.Traces, transport: "jaeger", ok: http.StatusAccepted,
		convert: func(b []byte, _ int64) (proto.Message, error) { return bridge.Jaeger(b) },
	},
	{
		path: "/api/v1/write", signal: model.Metrics, transport: "prometheus", ok: http.StatusNoContent,
		convert: func(b []byte, limit int64) (proto.Message, error) { return bridge.PrometheusRemoteWrite(b, int(limit)) },
	},
}

func (r *Receivers) bridgeExport(w http.ResponseWriter, req *http.Request, b bridgeSpec, maxBytes int64) {
	if req.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	// Remote write is snappy-compressed itself, not via Content-Encoding.
	data, code, err := readBody(w, req, maxBytes)
	if err != nil {
		r.p.Rejected(b.signal, b.transport)
		http.Error(w, err.Error(), code)
		return
	}
	msg, err := b.convert(data, maxBytes)
	if err != nil {
		r.p.Rejected(b.signal, b.transport)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	headers := make(map[string][]string, len(req.Header))
	for k, v := range req.Header {
		headers[strings.ToLower(k)] = v
	}
	_, marked := headers[forwarder.MarkerHeader]
	_, reply := r.p.Handle(b.signal, msg, nil, pipeline.Meta{
		Transport: b.transport, Peer: req.RemoteAddr, UserAgent: req.UserAgent(), Headers: headers, Size: len(data),
		NoCapture: marked,
	})
	out, err := wait(req.Context(), reply)
	if err != nil && !errors.Is(err, errNoPrimary) {
		return // client went away
	}
	if out == nil || out.State == flow.StateOK || out.State == flow.StatePartial {
		w.WriteHeader(b.ok)
		return
	}
	status, text := httpError(out)
	if out.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(out.RetryAfter.Seconds())))
	}
	http.Error(w, text, status)
}

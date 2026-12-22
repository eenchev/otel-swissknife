package receiver

import (
	"context"
	"errors"
	"net/http"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// intake is what an adapter gives the ingestion boundary: the decoded
// request for the pipeline, and the source side of the event.
type intake struct {
	sig model.Signal
	msg proto.Message
	// raw is the protobuf encoding of msg as received, or nil.
	raw  []byte
	meta pipeline.Meta
	// ev has the protocol, transport, encoding and the original payload;
	// ingest sets the rest.
	ev ingest.Event
	// admitted is the source of an event that crossed the boundary
	// already: one Arrow batch holds several requests.
	admitted *flow.Source
}

// SetBoundary sets the ingestion boundary (the ingestor role); nil for
// the standalone role. Set it before the receivers start.
func (r *Receivers) SetBoundary(b *ingest.Boundary) { r.boundary = b }

// ingest is the one way into the pipeline for every adapter. In the
// ingestor role it writes the event first: the request reaches the
// pipeline only after the event crossed the durable boundary. An error
// means the request was not accepted (see ingestError and
// ingestHTTPError).
func (r *Receivers) ingest(ctx context.Context, in *intake) (<-chan forwarder.Outcome, error) {
	switch b := r.boundary; {
	case in.admitted != nil:
		in.meta.Source = in.admitted
	case b.Active():
		ev := &in.ev
		ev.Signal, ev.Receiver = in.sig, in.meta.Transport
		ev.Peer, ev.UserAgent, ev.Headers = in.meta.Peer, in.meta.UserAgent, flow.Redact(in.meta.Headers)
		ev.NoCapture, ev.SelfTelemetry = in.meta.NoCapture, in.meta.SelfTelemetry
		ev.Items = model.CountItems(in.msg)
		if ev.Canonical == nil {
			ev.Canonical = in.raw
		}
		if ev.Canonical == nil {
			b, err := proto.Marshal(in.msg)
			if err != nil {
				return nil, err
			}
			ev.Canonical, in.raw = b, b
		}
		if err := b.Admit(ctx, ev); err != nil {
			r.p.Rejected(in.sig, in.meta.Transport, stats.ReasonIngest)
			return nil, err
		}
		in.meta.Source = ev.Source()
	}
	_, reply := r.p.Handle(in.sig, in.msg, in.raw, in.meta) //nolint:contextcheck // the OTTL chain takes no context
	return reply, nil
}

// ingestError is the gRPC status of a failed ingest: a retryable
// Unavailable, or InvalidArgument for an event that can never fit.
func ingestError(err error) error {
	if errors.Is(err, ingest.ErrTooLarge) {
		return status.Error(codes.InvalidArgument, err.Error())
	}
	return status.Error(codes.Unavailable, err.Error())
}

// ingestHTTPError is the HTTP status of a failed ingest: 503 (retryable,
// with Retry-After) or 413.
func ingestHTTPError(w http.ResponseWriter, err error) (code int, msg string) {
	if errors.Is(err, ingest.ErrTooLarge) {
		return http.StatusRequestEntityTooLarge, err.Error()
	}
	w.Header().Set("Retry-After", "1")
	return http.StatusServiceUnavailable, err.Error()
}

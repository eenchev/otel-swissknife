package pipeline

import (
	"context"

	"golang.org/x/sync/semaphore"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// own is the way of the requests that the proxy makes itself (Composer,
// load generator, replay) into the archive of an ingestor.
type own struct {
	b *ingest.Boundary
	// bytes bounds the requests that wait for their commit. A load waits
	// here, before it fills the writer that the real clients also use.
	bytes *semaphore.Weighted
	limit int64
}

// SetBoundary sets the ingestion boundary of the requests that the proxy
// makes itself (the ingestor role). At most limit bytes of them wait for
// their commit. Set it before the first Admit.
func (p *Pipeline) SetBoundary(b *ingest.Boundary, limit int64) {
	limit = max(limit, 1)
	p.own = &own{b: b, bytes: semaphore.NewWeighted(limit), limit: limit}
}

// SetDeliveries sends the results of the requests with a source to the
// analyzers (the ingestor role). Set it before the first Handle.
func (p *Pipeline) SetDeliveries(d *ingest.Deliveries) { p.deliveries = d }

// Durable reports whether Admit writes the requests to the archive.
func (p *Pipeline) Durable() bool { return p.own != nil }

// Admit writes a request that the proxy made itself to the ingress archive
// and returns its source for Meta.Source: the analyzers then inspect and
// capture it like the requests of the clients. raw is the encoding of msg.
// Without a boundary (the standalone role), it does nothing. After an
// error, do not forward the request.
func (p *Pipeline) Admit(
	ctx context.Context, sig model.Signal, msg proto.Message, raw []byte, meta Meta,
) (*flow.Source, error) {
	o := p.own
	if o == nil {
		return nil, nil //nolint:nilnil // standalone
	}
	n := min(int64(len(raw)), o.limit)
	if err := o.bytes.Acquire(ctx, n); err != nil {
		return nil, err
	}
	defer o.bytes.Release(n)
	ev := &ingest.Event{
		Signal: sig, Protocol: ingest.ProtocolInternal, Transport: ingest.TransportInternal,
		Encoding: ingest.EncodingProtobuf, Receiver: meta.Transport, Canonical: raw, RawOmitted: "internal",
		Items: model.CountItems(msg), Peer: meta.Peer, UserAgent: meta.UserAgent, Headers: flow.Redact(meta.Headers),
		NoCapture: meta.NoCapture,
	}
	if err := o.b.Admit(ctx, ev); err != nil {
		p.Rejected(sig, meta.Transport, stats.ReasonIngest)
		return nil, err
	}
	return ev.Source(), nil
}

// Submit is Admit and then Handle.
func (p *Pipeline) Submit(
	ctx context.Context, sig model.Signal, msg proto.Message, raw []byte, meta Meta,
) (req *flow.Request, reply <-chan forwarder.Outcome, err error) {
	if meta.Source, err = p.Admit(ctx, sig, msg, raw, meta); err != nil {
		return nil, nil, err
	}
	req, reply = p.Handle(sig, msg, raw, meta) //nolint:contextcheck // the OTTL chain takes no context
	return req, reply, nil
}

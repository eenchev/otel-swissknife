package compose

import (
	"context"
	"fmt"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
)

// SendFunc sends one request and returns the error of a failed send.
type SendFunc func(ctx context.Context, msg proto.Message, raw []byte, items int) error

// NewQueue makes the queue for the requests of one signal to a configured
// destination, or through the pipeline when dest is empty. origin is the
// transport name in the request log (replay, loadgen). capture false keeps
// the requests out of the captures. lanes is the most requests in flight to
// the destinations of a durable pipeline. Close the queue at the end.
func NewQueue(
	p *pipeline.Pipeline, dest string, sig model.Signal, origin string, capture bool, lanes int,
) (*Queue, error) {
	marker := map[string][]string{MarkerHeader: {origin}}
	if dest == "" {
		return proxyQueue(p, sig, pipeline.Meta{
			Transport: origin, Peer: origin, Headers: marker, NoCapture: !capture,
		}, lanes), nil
	}
	cfg, err := ResolveTarget(p, Target{Destination: dest})
	if err != nil {
		return nil, err
	}
	c, err := forwarder.NewClient(context.Background(), cfg)
	if err != nil {
		return nil, err
	}
	q := SyncQueue(func(ctx context.Context, msg proto.Message, raw []byte, items int) error {
		return outcomeErr(c.Send(ctx, &forwarder.Payload{
			Signal: sig, Msg: msg, Raw: raw, Headers: marker, Items: items,
			Request: flow.NewRequest(sig, origin, "", "", len(raw), items),
		}))
	})
	q.closeFn = func() { _ = c.Close() }
	return q, nil
}

func proxyQueue(p *pipeline.Pipeline, sig model.Signal, meta pipeline.Meta, lanes int) *Queue {
	q := &Queue{closeFn: func() {}}
	q.send = func(ctx context.Context, src *flow.Source, msg proto.Message, raw []byte, _ int) error {
		meta := meta
		meta.Size, meta.Source = len(raw), src
		_, reply := p.Handle(sig, msg, raw, meta) //nolint:contextcheck // the OTTL chain takes no context
		if reply != nil {
			select {
			case o := <-reply:
				return outcomeErr(o)
			case <-ctx.Done():
			}
		}
		return nil
	}
	if p.Durable() {
		q.lanes, q.slots = make([]chan struct{}, max(lanes, 1)), make(chan struct{}, maxAdmitting)
		q.admit = func(ctx context.Context, msg proto.Message, raw []byte) (*flow.Source, error) {
			return p.Admit(ctx, sig, msg, raw, meta)
		}
	}
	return q
}

func outcomeErr(o forwarder.Outcome) error {
	if o.State == flow.StateOK {
		return nil
	}
	if o.Error != "" {
		return fmt.Errorf("%s: %s", o.Destination, o.Error)
	}
	return fmt.Errorf("%s: %s", o.Destination, o.State)
}

// Build makes request number seq of a composed request: it resolves the
// placeholders, applies the edits and runs the custom steps. Call
// Prepare first, or the custom steps are compiled for each call.
func Build(req SendRequest, seq int) (msg proto.Message, raw []byte, err error) {
	if req.chain == nil && len(req.Processors) > 0 {
		if err := req.Prepare(); err != nil {
			return nil, nil, err
		}
	}
	return build(req, seq)
}

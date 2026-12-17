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

// NewSendFunc sends requests of one signal to a configured destination,
// or through the pipeline when dest is empty. origin is the transport
// name in the request log (replay, loadgen). capture false keeps the
// requests out of the captures. Call the close function at the end.
func NewSendFunc(
	p *pipeline.Pipeline, dest string, sig model.Signal, origin string, capture bool,
) (send SendFunc, closeFn func(), err error) {
	marker := map[string][]string{MarkerHeader: {origin}}
	if dest == "" {
		return func(ctx context.Context, msg proto.Message, raw []byte, _ int) error {
			_, reply := p.Handle(sig, msg, raw, pipeline.Meta{
				Transport: origin, Peer: origin, Headers: marker, Size: len(raw), NoCapture: !capture,
			})
			if reply != nil {
				select {
				case o := <-reply:
					return outcomeErr(o)
				case <-ctx.Done():
				}
			}
			return nil
		}, func() {}, nil
	}
	cfg, err := ResolveTarget(p, Target{Destination: dest})
	if err != nil {
		return nil, nil, err
	}
	c, err := forwarder.NewClient(context.Background(), cfg)
	if err != nil {
		return nil, nil, err
	}
	return func(ctx context.Context, msg proto.Message, raw []byte, items int) error {
		return outcomeErr(c.Send(ctx, &forwarder.Payload{
			Signal: sig, Msg: msg, Raw: raw, Headers: marker, Items: items,
			Request: flow.NewRequest(sig, origin, "", "", len(raw), items),
		}))
	}, func() { _ = c.Close() }, nil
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

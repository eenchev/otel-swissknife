package pipeline

import (
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/sampling"
)

// TransportTailSampling marks the requests that the tail sampler sends.
const TransportTailSampling = "tail_sampling"

// SetSampling puts a new head and tail sampler in place. The old sampler
// decides its waiting traces first.
func (p *Pipeline) SetSampling(cfg config.Sampling) error {
	s, err := sampling.NewSampler(cfg, p.sendSampled)
	if err != nil {
		return err
	}
	if old := p.sampler.Swap(s); old != nil {
		old.Close()
	}
	return nil
}

// Sampler returns the live sampler (nil before SetSampling).
func (p *Pipeline) Sampler() *sampling.Sampler { return p.sampler.Load() }

// sample runs the sampler on forwarded traces. A nil message means that
// nothing goes out now.
func (p *Pipeline) sample(
	sig model.Signal, msg proto.Message, raw []byte, req *flow.Request,
) (out proto.Message, outRaw []byte) {
	s := p.sampler.Load()
	tr, ok := msg.(*coltracepb.ExportTraceServiceRequest)
	if sig != model.Traces || !ok || !s.Active() {
		return msg, raw
	}
	kept := s.Process(tr)
	n := model.CountItems(kept)
	req.Forwarded = &n
	if kept == nil {
		return nil, nil
	}
	return kept, nil
}

// sendSampled forwards the traces that the tail sampler keeps, as a new
// request in the request log. The request has no client headers.
func (p *Pipeline) sendSampled(m *coltracepb.ExportTraceServiceRequest) {
	n := model.CountItems(m)
	req := flow.NewRequest(model.Traces, TransportTailSampling, "", "", proto.Size(m), n)
	p.Requests[model.Traces].Add(req)
	p.Forward.Dispatch(&forwarder.Payload{Signal: model.Traces, Msg: m, Items: n, Request: req})
}

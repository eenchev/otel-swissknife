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
	s, err := sampling.NewSampler(cfg, p.sendSampled, p.samplingCount(cfg))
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

// sample runs the sampler on forwarded traces. nil means that nothing
// goes out now.
func (p *Pipeline) sample(in *forwarder.Payload) *forwarder.Payload {
	s := p.sampler.Load()
	if in.Signal != model.Traces || !s.Active() {
		return in
	}
	tr, ok := in.Msg.(*coltracepb.ExportTraceServiceRequest)
	if !ok {
		tr = &coltracepb.ExportTraceServiceRequest{}
		if err := proto.Unmarshal(in.Raw, tr); err != nil {
			return in
		}
	}
	kept := s.Process(tr)
	n := model.CountItems(kept)
	in.Request.Forwarded = &n
	if kept == nil {
		return nil
	}
	in.Msg, in.Raw, in.Items = kept, nil, n
	return in
}

// sendSampled forwards the traces that the tail sampler keeps, as a new
// request in the request log. The request has no client headers.
func (p *Pipeline) sendSampled(m *coltracepb.ExportTraceServiceRequest) {
	n := model.CountItems(m)
	req := flow.NewRequest(model.Traces, TransportTailSampling, "", "", proto.Size(m), n)
	p.Requests[model.Traces].Add(req)
	p.Forward.Dispatch(&forwarder.Payload{Signal: model.Traces, Msg: m, Items: n, Request: req})
}

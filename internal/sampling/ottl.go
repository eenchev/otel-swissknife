package sampling

import (
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/transform"
)

// ottlCondition samples a trace when a span or a span event matches a
// condition. It runs the conditions as a filter of the transform package:
// a filter removes what matches, so fewer spans or events means a match.
func ottlCondition(p *Policy) (evaluator, error) {
	c := p.OTTLCondition
	if c == nil || len(c.Span)+len(c.SpanEvent) == 0 {
		return nil, missing(p.Type)
	}
	var steps []config.Processor
	if len(c.Span) > 0 {
		steps = append(steps, config.Processor{
			Name: p.Name + " span", Type: "filter", Signal: "traces", Context: "span", Conditions: c.Span,
		})
	}
	var evSteps []config.Processor
	if len(c.SpanEvent) > 0 {
		evSteps = append(evSteps, config.Processor{
			Name: p.Name + " spanevent", Type: "filter", Signal: "traces", Context: "spanevent", Conditions: c.SpanEvent,
		})
	}
	spans, err := transform.Compile(steps)
	if err != nil {
		return nil, err
	}
	events, err := transform.Compile(evSteps)
	if err != nil {
		return nil, err
	}
	return func(t *Trace) Decision {
		return yes(removes(spans, t, model.CountTraces) || removes(events, t, countEvents))
	}, nil
}

// removes is true when the chain removes spans or events from the trace.
func removes(ch *transform.Chain, t *Trace, count func(*coltracepb.ExportTraceServiceRequest) int) bool {
	if !ch.Active(model.Traces) {
		return false
	}
	out, _, err := ch.Apply(model.Traces, t.Request, nil)
	if err != nil {
		return false
	}
	if out == nil {
		return true
	}
	req, _ := out.(*coltracepb.ExportTraceServiceRequest)
	return count(req) < count(t.Request)
}

func countEvents(req *coltracepb.ExportTraceServiceRequest) (n int) {
	model.WalkTraces(req, func(v *model.View) { n += len(v.Span().GetEvents()) })
	return n
}

package sampling

import (
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/numutil"
)

// Trace is the spans of one trace, as the processor sees them after the
// decision wait.
type Trace struct {
	ID    []byte
	Spans []Span
	// Request has all the spans, for the OTTL conditions.
	Request *coltracepb.ExportTraceServiceRequest
}

// Span is one span with its resource.
type Span struct {
	Span     *tracepb.Span
	Resource *resourcepb.Resource
}

// NewTrace makes a trace from a request that holds its spans.
func NewTrace(req *coltracepb.ExportTraceServiceRequest) *Trace {
	t := &Trace{Request: req}
	model.WalkTraces(req, func(v *model.View) {
		if t.ID == nil {
			t.ID = v.Span().GetTraceId()
		}
		t.Spans = append(t.Spans, Span{Span: v.Span(), Resource: v.Resource})
	})
	return t
}

// DurationMs is the time from the first span start to the last span end.
func (t *Trace) DurationMs() int64 {
	var first, last uint64
	for i, s := range t.Spans {
		st, end := s.Span.GetStartTimeUnixNano(), s.Span.GetEndTimeUnixNano()
		if i == 0 || st < first {
			first = st
		}
		last = max(last, end)
	}
	if last < first {
		return 0
	}
	return numutil.I64((last - first) / 1e6)
}

func (t *Trace) anySpan(fn func(*tracepb.Span) bool) bool {
	for _, s := range t.Spans {
		if fn(s.Span) {
			return true
		}
	}
	return false
}

// anyAttr is true when the key on a resource or a span has a value for
// which fn is true.
func (t *Trace) anyAttr(key string, fn func(*commonpb.AnyValue) bool) bool {
	var lastRes *resourcepb.Resource
	for _, s := range t.Spans {
		if s.Resource != lastRes {
			lastRes = s.Resource
			if v, ok := model.LookupAttr(s.Resource.GetAttributes(), key); ok && fn(v) {
				return true
			}
		}
		if v, ok := model.LookupAttr(s.Span.GetAttributes(), key); ok && fn(v) {
			return true
		}
	}
	return false
}

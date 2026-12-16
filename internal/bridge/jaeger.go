package bridge

import (
	"fmt"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

// jaeger.thrift SpanRefType.
const (
	jRefFollowsFrom = 1
)

type jaegerTag struct {
	key   string
	value *commonpb.AnyValue
}

type jaegerRef struct {
	typ                 int32
	traceLow, traceHigh int64
	spanID              int64
}

// Jaeger converts a Thrift-binary jaeger.Batch, as Jaeger clients POST
// to the collector's /api/traces.
func Jaeger(data []byte) (*coltracepb.ExportTraceServiceRequest, error) {
	return jaegerBatch(&thriftReader{b: data})
}

// jaegerBatch reads a jaeger.Batch struct in either Thrift protocol.
func jaegerBatch(r tproto) (*coltracepb.ExportTraceServiceRequest, error) {
	var service string
	var procTags []*commonpb.KeyValue
	var spans []*tracepb.Span
	err := r.structFields(func(id int16, typ byte) (bool, error) {
		switch {
		case id == 1 && typ == tStruct:
			return true, r.structFields(func(id int16, typ byte) (bool, error) {
				switch {
				case id == 1 && typ == tString:
					s, err := r.str()
					service = s
					return true, err
				case id == 2 && typ == tList:
					tags, err := readTags(r)
					procTags = tags
					return true, err
				}
				return false, nil
			})
		case id == 2 && typ == tList:
			return true, r.list(func(byte) error {
				sp, err := readSpan(r)
				spans = append(spans, sp)
				return err
			})
		}
		return false, nil
	})
	if err != nil {
		return nil, fmt.Errorf("jaeger thrift batch: %w", err)
	}
	g := newGroup("jaeger")
	for _, sp := range spans {
		g.add(service, func() *resourcepb.Resource { return resource(service, procTags...) }, sp)
	}
	return &coltracepb.ExportTraceServiceRequest{ResourceSpans: g.list()}, nil
}

func readTags(r tproto) ([]*commonpb.KeyValue, error) {
	var out []*commonpb.KeyValue
	err := r.list(func(byte) error {
		t, err := readTag(r)
		if err == nil && t.value != nil {
			out = append(out, &commonpb.KeyValue{Key: t.key, Value: t.value})
		}
		return err
	})
	return out, err
}

func readTag(r tproto) (jaegerTag, error) {
	var t jaegerTag
	err := r.structFields(func(id int16, typ byte) (bool, error) {
		var err error
		switch {
		case id == 1 && typ == tString:
			t.key, err = r.str()
		case id == 3 && typ == tString:
			var s string
			s, err = r.str()
			t.value = &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: s}}
		case id == 4 && typ == tDouble:
			var d float64
			d, err = r.double()
			t.value = &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: d}}
		case id == 5 && typ == tBool:
			var b bool
			b, err = r.boolean()
			t.value = &commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: b}}
		case id == 6 && typ == tI64:
			var v int64
			v, err = r.i64()
			t.value = &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: v}}
		case id == 7 && typ == tString:
			var s string
			s, err = r.str()
			t.value = &commonpb.AnyValue{Value: &commonpb.AnyValue_BytesValue{BytesValue: []byte(s)}}
		default:
			return false, nil
		}
		return true, err
	})
	return t, err
}

type jaegerSpan struct {
	sp                  *tracepb.Span
	traceLow, traceHigh int64
	parent              int64
	start, dur          int64
	tags                []*commonpb.KeyValue
	refs                []jaegerRef
}

func readSpan(r tproto) (*tracepb.Span, error) {
	j := &jaegerSpan{sp: &tracepb.Span{}}
	if err := r.structFields(j.field(r)); err != nil {
		return nil, err
	}
	sp := j.sp
	sp.TraceId = append(u64(j.traceHigh), u64(j.traceLow)...)
	if j.parent != 0 {
		sp.ParentSpanId = u64(j.parent)
	}
	sp.StartTimeUnixNano, sp.EndTimeUnixNano = micros(j.start), micros(j.start+j.dur)
	for _, ref := range j.refs {
		switch {
		case ref.typ == jRefFollowsFrom:
			sp.Links = append(sp.Links, &tracepb.Span_Link{
				TraceId: append(u64(ref.traceHigh), u64(ref.traceLow)...), SpanId: u64(ref.spanID),
			})
		case sp.ParentSpanId == nil:
			sp.ParentSpanId = u64(ref.spanID)
		}
	}
	applyTags(sp, j.tags)
	return sp, nil
}

func (j *jaegerSpan) field(r tproto) func(int16, byte) (bool, error) {
	return func(id int16, typ byte) (bool, error) {
		if typ == tI64 {
			return j.number(r, id)
		}
		var err error
		switch {
		case id == 5 && typ == tString:
			j.sp.Name, err = r.str()
		case id == 6 && typ == tList:
			err = r.list(func(byte) error {
				ref, err := readRef(r)
				j.refs = append(j.refs, ref)
				return err
			})
		case id == 10 && typ == tList:
			j.tags, err = readTags(r)
		case id == 11 && typ == tList:
			err = r.list(func(byte) error {
				ev, err := readLog(r)
				j.sp.Events = append(j.sp.Events, ev)
				return err
			})
		default:
			return false, nil
		}
		return true, err
	}
}

// number reads the span's i64 fields: ids and timing.
func (j *jaegerSpan) number(r tproto, id int16) (bool, error) {
	var dst *int64
	var spanID int64
	switch id {
	case 1:
		dst = &j.traceLow
	case 2:
		dst = &j.traceHigh
	case 3:
		dst = &spanID
	case 4:
		dst = &j.parent
	case 8:
		dst = &j.start
	case 9:
		dst = &j.dur
	default:
		return false, nil
	}
	v, err := r.i64()
	*dst = v
	if id == 3 {
		j.sp.SpanId = u64(spanID)
	}
	return true, err
}

func readRef(r tproto) (jaegerRef, error) {
	var ref jaegerRef
	err := r.structFields(func(id int16, typ byte) (bool, error) {
		var err error
		switch {
		case id == 1 && typ == tI32:
			ref.typ, err = r.i32()
		case id == 2 && typ == tI64:
			ref.traceLow, err = r.i64()
		case id == 3 && typ == tI64:
			ref.traceHigh, err = r.i64()
		case id == 4 && typ == tI64:
			ref.spanID, err = r.i64()
		default:
			return false, nil
		}
		return true, err
	})
	return ref, err
}

func readLog(r tproto) (*tracepb.Span_Event, error) {
	ev := &tracepb.Span_Event{Name: "log"}
	err := r.structFields(func(id int16, typ byte) (bool, error) {
		switch {
		case id == 1 && typ == tI64:
			ts, err := r.i64()
			ev.TimeUnixNano = micros(ts)
			return true, err
		case id == 2 && typ == tList:
			tags, err := readTags(r)
			for _, t := range tags {
				if t.GetKey() == "event" || t.GetKey() == "message" {
					ev.Name = t.GetValue().GetStringValue()
				} else {
					ev.Attributes = append(ev.Attributes, t)
				}
			}
			return true, err
		}
		return false, nil
	})
	return ev, err
}

// applyTags maps span.kind, error and otel.status_* tags to OTLP fields
// and keeps the rest as attributes.
func applyTags(sp *tracepb.Span, tags []*commonpb.KeyValue) {
	for _, t := range tags {
		v := t.GetValue()
		switch t.GetKey() {
		case "span.kind":
			sp.Kind = kind(v.GetStringValue())
		case "error":
			if v.GetBoolValue() || v.GetStringValue() == "true" {
				sp.Status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR, Message: sp.GetStatus().GetMessage()}
			}
		case "otel.status_description":
			sp.Status = &tracepb.Status{Code: sp.GetStatus().GetCode(), Message: v.GetStringValue()}
		default:
			sp.Attributes = append(sp.Attributes, t)
		}
	}
}

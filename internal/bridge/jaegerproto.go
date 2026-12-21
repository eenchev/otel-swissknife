package bridge

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protowire"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// JaegerProto converts a jaeger.api_v2.PostSpansRequest, the body of the
// Jaeger collector's gRPC CollectorService/PostSpans (model.proto):
// PostSpansRequest{1: Batch{1: spans, 2: process}}.
func JaegerProto(data []byte) (*coltracepb.ExportTraceServiceRequest, error) {
	g := newGroup("jaeger")
	err := fields(data, func(num protowire.Number, typ protowire.Type, v []byte, _ uint64) error {
		if num != 1 || typ != protowire.BytesType {
			return nil
		}
		return protoBatch(v, g)
	})
	if err != nil {
		return nil, fmt.Errorf("jaeger PostSpansRequest: %w", err)
	}
	return &coltracepb.ExportTraceServiceRequest{ResourceSpans: g.list()}, nil
}

type protoProcess struct {
	service string
	tags    []*commonpb.KeyValue
}

// key is the same only for the same service with the same tags: two hosts
// of one service are two resources.
func (p protoProcess) key() string {
	var b strings.Builder
	b.WriteString(strconv.Quote(p.service))
	for _, t := range p.tags {
		b.WriteString(strconv.Quote(t.GetKey()) + strconv.Quote(model.AnyToString(t.GetValue())))
	}
	return b.String()
}

func protoBatch(b []byte, g *groupSpans) error {
	var batchProc protoProcess
	type item struct {
		sp   *tracepb.Span
		proc *protoProcess
	}
	var items []item
	err := fields(b, func(num protowire.Number, typ protowire.Type, v []byte, _ uint64) error {
		if typ != protowire.BytesType {
			return nil
		}
		switch int(num) {
		case 1:
			sp, proc, err := protoSpan(v)
			items = append(items, item{sp, proc})
			return err
		case 2:
			p, err := protoProc(v)
			batchProc = p
			return err
		}
		return nil
	})
	for _, it := range items {
		p := batchProc
		if it.proc != nil {
			p = *it.proc
		}
		g.add(p.key(), func() *resourcepb.Resource { return resource(p.service, p.tags...) }, it.sp)
	}
	return err
}

func protoProc(b []byte) (protoProcess, error) {
	var p protoProcess
	err := fields(b, func(num protowire.Number, typ protowire.Type, v []byte, _ uint64) error {
		switch {
		case num == 1 && typ == protowire.BytesType:
			p.service = string(v)
		case num == 2 && typ == protowire.BytesType:
			kv, err := protoKV(v)
			if kv != nil {
				p.tags = append(p.tags, kv)
			}
			return err
		}
		return nil
	})
	return p, err
}

// protoKV reads KeyValue{1 key, 2 v_type, 3 v_str, 4 v_bool, 5 v_int64,
// 6 v_float64, 7 v_binary}; the type decides which value counts.
func protoKV(b []byte) (*commonpb.KeyValue, error) {
	var key, s string
	var vtype, num uint64
	var bin []byte
	err := fields(b, func(n protowire.Number, _ protowire.Type, v []byte, x uint64) error {
		switch int(n) {
		case 1:
			key = string(v)
		case 2:
			vtype = x
		case 3:
			s = string(v)
		case 4, 5, 6:
			num = x
		case 7:
			bin = v
		}
		return nil
	})
	val := &commonpb.AnyValue{}
	switch vtype {
	case 1:
		val.Value = &commonpb.AnyValue_BoolValue{BoolValue: num != 0}
	case 2:
		val.Value = &commonpb.AnyValue_IntValue{IntValue: int64(num)}
	case 3:
		val.Value = &commonpb.AnyValue_DoubleValue{DoubleValue: math.Float64frombits(num)}
	case 4:
		val.Value = &commonpb.AnyValue_BytesValue{BytesValue: append([]byte(nil), bin...)}
	default:
		val.Value = &commonpb.AnyValue_StringValue{StringValue: s}
	}
	return &commonpb.KeyValue{Key: key, Value: val}, err
}

// protoTime reads a Timestamp or Duration {1 seconds, 2 nanos} as ns.
func protoTime(b []byte) (int64, error) {
	var sec, nanos int64
	err := fields(b, func(n protowire.Number, _ protowire.Type, _ []byte, x uint64) error {
		switch int(n) {
		case 1:
			sec = int64(x) //nolint:gosec // int64 on the wire
		case 2:
			nanos = int64(int32(x)) //nolint:gosec // int32 on the wire
		}
		return nil
	})
	return sec*1e9 + nanos, err
}

type protoSpanState struct {
	sp         *tracepb.Span
	start, dur int64
	tags       []*commonpb.KeyValue
	proc       *protoProcess
}

// protoSpan reads Span{1 trace_id, 2 span_id, 3 operation_name,
// 4 references, 6 start_time, 7 duration, 8 tags, 9 logs, 10 process}.
func protoSpan(b []byte) (*tracepb.Span, *protoProcess, error) {
	st := &protoSpanState{sp: &tracepb.Span{}}
	err := fields(b, func(n protowire.Number, typ protowire.Type, v []byte, _ uint64) error {
		if typ != protowire.BytesType {
			return nil
		}
		return st.field(n, v)
	})
	if err != nil {
		return nil, nil, err
	}
	sp := st.sp
	sp.StartTimeUnixNano = nanosU(st.start)
	sp.EndTimeUnixNano = nanosU(st.start + st.dur)
	applyTags(sp, st.tags)
	return sp, st.proc, nil
}

func nanosU(ns int64) uint64 {
	if ns <= 0 {
		return 0
	}
	return uint64(ns)
}

func (st *protoSpanState) field(n protowire.Number, v []byte) error {
	var err error
	switch int(n) {
	case 1:
		st.sp.TraceId = append([]byte(nil), v...)
	case 2:
		st.sp.SpanId = append([]byte(nil), v...)
	case 3:
		st.sp.Name = string(v)
	case 4:
		err = st.ref(v)
	case 6:
		st.start, err = protoTime(v)
	case 7:
		st.dur, err = protoTime(v)
	case 8:
		var kv *commonpb.KeyValue
		kv, err = protoKV(v)
		st.tags = append(st.tags, kv)
	case 9:
		var ev *tracepb.Span_Event
		ev, err = protoLog(v)
		st.sp.Events = append(st.sp.Events, ev)
	case 10:
		var p protoProcess
		p, err = protoProc(v)
		st.proc = &p
	}
	return err
}

// ref reads SpanRef{1 trace_id, 2 span_id, 3 ref_type}: the first
// CHILD_OF is the parent, FOLLOWS_FROM becomes a link.
func (st *protoSpanState) ref(b []byte) error {
	var tid, sid []byte
	var typ uint64
	err := fields(b, func(n protowire.Number, _ protowire.Type, v []byte, x uint64) error {
		switch int(n) {
		case 1:
			tid = append([]byte(nil), v...)
		case 2:
			sid = append([]byte(nil), v...)
		case 3:
			typ = x
		}
		return nil
	})
	switch {
	case typ == jRefFollowsFrom:
		st.sp.Links = append(st.sp.Links, &tracepb.Span_Link{TraceId: tid, SpanId: sid})
	case st.sp.ParentSpanId == nil:
		st.sp.ParentSpanId = sid
	}
	return err
}

// protoLog reads Log{1 timestamp, 2 fields}.
func protoLog(b []byte) (*tracepb.Span_Event, error) {
	ev := &tracepb.Span_Event{Name: "log"}
	err := fields(b, func(n protowire.Number, _ protowire.Type, v []byte, _ uint64) error {
		switch int(n) {
		case 1:
			ns, err := protoTime(v)
			ev.TimeUnixNano = nanosU(ns)
			return err
		case 2:
			kv, err := protoKV(v)
			if k := kv.GetKey(); k == "event" || k == "message" {
				ev.Name = kv.GetValue().GetStringValue()
			} else {
				ev.Attributes = append(ev.Attributes, kv)
			}
			return err
		}
		return nil
	})
	return ev, err
}

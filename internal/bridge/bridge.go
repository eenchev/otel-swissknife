// Package bridge converts other telemetry protocols to OTLP: Zipkin v2
// JSON spans, Jaeger Thrift batches and Prometheus remote-write samples.
// Only the common fields are mapped; see docs/protocol-bridges.md.
package bridge

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"strconv"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

func str(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

func intAttr(k string, v int64) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: v}}}
}

func resource(service string, attrs ...*commonpb.KeyValue) *resourcepb.Resource {
	if service == "" {
		service = "unknown_service"
	}
	return &resourcepb.Resource{Attributes: append([]*commonpb.KeyValue{str("service.name", service)}, attrs...)}
}

// hexID decodes a hex id of up to n bytes, left-padded with zeros (64-bit
// trace ids become 128-bit).
func hexID(s string, n int) ([]byte, error) {
	if s == "" {
		return nil, nil
	}
	if len(s)%2 == 1 {
		s = "0" + s
	}
	b, err := hex.DecodeString(s)
	if err != nil || len(b) > n {
		return nil, errors.New("bad id " + strconv.Quote(s))
	}
	out := make([]byte, n)
	copy(out[n-len(b):], b)
	return out, nil
}

func u64(v int64) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, uint64(v)) //nolint:gosec // ids are bit patterns
	return b
}

func micros(us int64) uint64 {
	if us <= 0 {
		return 0
	}
	return uint64(us) * 1000
}

func kind(k string) tracepb.Span_SpanKind {
	switch k {
	case "SERVER", "server":
		return tracepb.Span_SPAN_KIND_SERVER
	case "CLIENT", "client":
		return tracepb.Span_SPAN_KIND_CLIENT
	case "PRODUCER", "producer":
		return tracepb.Span_SPAN_KIND_PRODUCER
	case "CONSUMER", "consumer":
		return tracepb.Span_SPAN_KIND_CONSUMER
	case "internal":
		return tracepb.Span_SPAN_KIND_INTERNAL
	}
	return tracepb.Span_SPAN_KIND_UNSPECIFIED
}

// groupSpans puts spans under one resource per service, keeping order.
type groupSpans struct {
	order []string
	by    map[string]*tracepb.ResourceSpans
	scope *commonpb.InstrumentationScope
}

func newGroup(scope string) *groupSpans {
	return &groupSpans{by: map[string]*tracepb.ResourceSpans{}, scope: &commonpb.InstrumentationScope{Name: scope}}
}

func (g *groupSpans) add(key string, res func() *resourcepb.Resource, sp *tracepb.Span) {
	rs, ok := g.by[key]
	if !ok {
		rs = &tracepb.ResourceSpans{Resource: res(), ScopeSpans: []*tracepb.ScopeSpans{{Scope: g.scope}}}
		g.by[key] = rs
		g.order = append(g.order, key)
	}
	rs.ScopeSpans[0].Spans = append(rs.ScopeSpans[0].Spans, sp)
}

func (g *groupSpans) list() []*tracepb.ResourceSpans {
	out := make([]*tracepb.ResourceSpans, 0, len(g.order))
	for _, k := range g.order {
		out = append(out, g.by[k])
	}
	return out
}

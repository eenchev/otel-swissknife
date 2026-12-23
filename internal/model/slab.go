package model

import (
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

// slab gives zero values of T. With reuse, reset takes them all back for
// the next request; without it, each value is a new one that the garbage
// collector owns.
type slab[T any] struct {
	reuse  bool
	blocks [][]T // of blockLen values, or of one larger run
	block  int   // the block in use
	used   int   // its used values
}

const (
	blockLen  = 512
	maxBlocks = 64 // kept for the next request
)

// run returns n values, one after the other.
func (s *slab[T]) run(n int) []T {
	if !s.reuse {
		return make([]T, n)
	}
	for ; s.block < len(s.blocks); s.block, s.used = s.block+1, 0 {
		if b := s.blocks[s.block]; len(b)-s.used >= n {
			s.used += n
			return b[s.used-n : s.used : s.used]
		}
	}
	s.blocks = append(s.blocks, make([]T, max(n, blockLen)))
	s.used = n
	return s.blocks[s.block][:n:n]
}

func (s *slab[T]) one() *T {
	if !s.reuse {
		return new(T)
	}
	if s.block < len(s.blocks) {
		if b := s.blocks[s.block]; s.used < len(b) {
			s.used++
			return &b[s.used-1]
		}
	}
	return &s.run(1)[0]
}

// reset clears the used values: they do not keep other memory.
func (s *slab[T]) reset() {
	for i, b := range s.blocks {
		switch {
		case i < s.block:
			clear(b)
		case i == s.block:
			clear(b[:s.used])
		}
	}
	if len(s.blocks) > maxBlocks {
		clear(s.blocks[maxBlocks:])
		s.blocks = s.blocks[:maxBlocks]
	}
	s.block, s.used = 0, 0
}

// resetter is a slab of any type.
type resetter interface {
	reset()
	setReuse()
}

func (s *slab[T]) setReuse() { s.reuse = true }

// msgs gives messages of one type and the lists of them.
type msgs[T any] struct {
	slab[T]
	ptrs slab[*T]
}

func (m *msgs[T]) list(n int) []*T {
	if n == 0 {
		return nil
	}
	return m.ptrs.run(n)[:0]
}

func (m *msgs[T]) reset() {
	m.slab.reset()
	m.ptrs.reset()
}

func (m *msgs[T]) setReuse() { m.reuse, m.ptrs.reuse = true, true }

// memory has the slabs of the types that a request has many of. The rare
// types get new memory.
type memory struct {
	resources    msgs[resourcepb.Resource]
	scopes       msgs[commonpb.InstrumentationScope]
	attrs        slab[attr]
	kvs          slab[*commonpb.KeyValue]
	values       msgs[commonpb.AnyValue]
	strs         slab[commonpb.AnyValue_StringValue]
	ints         slab[commonpb.AnyValue_IntValue]
	doubles      slab[commonpb.AnyValue_DoubleValue]
	bools        slab[commonpb.AnyValue_BoolValue]
	resSpans     msgs[tracepb.ResourceSpans]
	scopeSpans   msgs[tracepb.ScopeSpans]
	spans        msgs[tracepb.Span]
	events       msgs[tracepb.Span_Event]
	status       slab[tracepb.Status]
	resLogs      msgs[logspb.ResourceLogs]
	scopeLogs    msgs[logspb.ScopeLogs]
	logs         msgs[logspb.LogRecord]
	resMetrics   msgs[metricspb.ResourceMetrics]
	scopeMetrics msgs[metricspb.ScopeMetrics]
	metrics      msgs[metricspb.Metric]
	numbers      msgs[metricspb.NumberDataPoint]
	asInts       slab[metricspb.NumberDataPoint_AsInt]
	asDoubles    slab[metricspb.NumberDataPoint_AsDouble]
	hists        msgs[metricspb.HistogramDataPoint]
	floats       slab[float64]
	uints        slab[uint64]
}

func (m *memory) all() []resetter {
	return []resetter{
		&m.resources, &m.scopes, &m.attrs, &m.kvs, &m.values, &m.strs, &m.ints, &m.doubles, &m.bools,
		&m.resSpans, &m.scopeSpans, &m.spans, &m.events, &m.status,
		&m.resLogs, &m.scopeLogs, &m.logs,
		&m.resMetrics, &m.scopeMetrics, &m.metrics, &m.numbers, &m.asInts, &m.asDoubles, &m.hists, &m.floats, &m.uints,
	}
}

package model

import (
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"
)

// Unify returns copies of views in which equal resources, scopes and
// metrics are the same object, so BuildRequest puts items of different
// requests into one group. The given views do not change.
func Unify(views []*View) []*View {
	resources := newSame[*resourcepb.Resource]()
	scopes := newSame[*commonpb.InstrumentationScope]()
	metrics := newSame[*metricspb.Metric]()
	itself := func(m proto.Message) proto.Message { return m }
	out := make([]*View, len(views))
	for i, v := range views {
		c := *v
		c.Resource = resources.of(v.Resource, itself)
		c.Scope = scopes.of(v.Scope, itself)
		if v.metric != nil {
			c.metric = metrics.of(v.metric, func(proto.Message) proto.Message { return emptyMetricLike(v.metric) })
		}
		out[i] = &c
	}
	return out
}

// message is a protobuf message that can be a map key.
type message interface {
	comparable
	proto.Message
}

// same finds the first of equal messages.
type same[T message] struct {
	seen  map[T]T
	first map[string]T
}

func newSame[T message]() same[T] {
	return same[T]{seen: map[T]T{}, first: map[string]T{}}
}

// of returns the first message with the same identity as m.
func (s same[T]) of(m T, identity func(proto.Message) proto.Message) T {
	if f, ok := s.seen[m]; ok {
		return f
	}
	f := m
	// A message that cannot be encoded stays on its own.
	if b, err := (proto.MarshalOptions{Deterministic: true}).Marshal(identity(m)); err == nil {
		if known, ok := s.first[string(b)]; ok {
			f = known
		} else {
			s.first[string(b)] = m
		}
	}
	s.seen[m] = f
	return f
}

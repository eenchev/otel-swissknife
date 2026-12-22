package checks

import (
	"strconv"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// Backend-limit rules. Their level is "limit".
const (
	RequestTooLarge = "request_too_large"
	NameTooLong     = "attribute_name_too_long"
	ValueTooLong    = "attribute_value_too_long"
	TooManyAttrs    = "too_many_attributes"
	TooManyLabels   = "too_many_labels"
	BodyTooLarge    = "log_body_too_large"
	TooManySeries   = "too_many_series"
	TooManyValues   = "too_many_attribute_values"
)

// LimitRules lists the backend-limit rules in a fixed order.
var LimitRules = []string{
	RequestTooLarge, NameTooLong, ValueTooLong, TooManyAttrs, TooManyLabels, BodyTooLarge, TooManySeries, TooManyValues,
}

// SetLimits sets the backend limits for the next requests.
func (c *Checker) SetLimits(l config.Limits) { c.limits.Store(&l) }

// Limits returns the current backend limits.
func (c *Checker) Limits() config.Limits {
	if l := c.limits.Load(); l != nil {
		return *l
	}
	return config.Limits{}
}

// LimitCounts returns how many times each backend limit was hit by sig
// since the start. Reset does not clear them, so they work as counters.
func (c *Checker) LimitCounts(sig model.Signal) map[string]uint64 { return c.counts(sig, LimitRules) }

// CheckCounts returns how many times each schema and semantic-convention
// rule found a problem in sig since the start, as LimitCounts.
func (c *Checker) CheckCounts(sig model.Signal) map[string]uint64 { return c.counts(sig, CheckRules) }

func (c *Checker) counts(sig model.Signal, rules []string) map[string]uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]uint64, len(rules))
	for _, r := range rules {
		out[r] = c.hits[sig][r]
	}
	return out
}

func over(limit int64) string { return "over the limit of " + strconv.FormatInt(limit, 10) }

// limitRequest checks the size of the whole request, once per request.
func (s *Session) limitRequest(v *model.View) {
	if m := int64(s.lim.MaxRequestSize); m > 0 && int64(s.size) > m {
		s.addMax(v, RequestTooLarge, "request", "payload", over(m)+" bytes", s.size)
	}
}

// limitAttrs checks the count, key length and value length of attributes.
// countLimit is MaxAttributes or, for data points, MaxMetricLabels.
func (s *Session) limitAttrs(v *model.View, where string, kvs []*commonpb.KeyValue, countRule string, countLimit int) {
	if countLimit > 0 && len(kvs) > countLimit {
		s.addMax(v, countRule, where, "attributes", over(int64(countLimit)), len(kvs))
	}
	nameMax, valMax := s.lim.MaxAttributeNameLength, s.lim.MaxAttributeValueLength
	if nameMax <= 0 && valMax <= 0 {
		return
	}
	for _, kv := range kvs {
		k := kv.GetKey()
		if nameMax > 0 && len(k) > nameMax {
			s.addMax(v, NameTooLong, where, k, over(int64(nameMax))+" bytes", len(k))
		}
		if n := valueLen(kv.GetValue()); valMax > 0 && n > valMax {
			s.addMax(v, ValueTooLong, where, k, over(int64(valMax))+" bytes", n)
		}
	}
}

// limitItem runs the limit checks of one span, data point or log.
func (s *Session) limitItem(v *model.View, where string) {
	switch v.Signal {
	case model.Metrics:
		s.limitAttrs(v, where, v.Attrs, TooManyLabels, s.lim.MaxMetricLabels)
		s.limitCardinality(v)
	case model.Logs:
		s.limitAttrs(v, where, v.Attrs, TooManyAttrs, s.lim.MaxAttributes)
		if m := int64(s.lim.MaxLogBodySize); m > 0 {
			if n := valueLen(v.Log().GetBody()); int64(n) > m {
				s.addMax(v, BodyTooLarge, where, "body", over(m)+" bytes", n)
			}
		}
	default:
		s.limitAttrs(v, where, v.Attrs, TooManyAttrs, s.lim.MaxAttributes)
	}
}

// valueLen is the length of a string or bytes value, the encoded size of
// an array or map, and 0 for a number or bool.
func valueLen(v *commonpb.AnyValue) int {
	switch x := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return len(x.StringValue)
	case *commonpb.AnyValue_BytesValue:
		return len(x.BytesValue)
	case *commonpb.AnyValue_ArrayValue, *commonpb.AnyValue_KvlistValue:
		return proto.Size(v)
	}
	return 0
}

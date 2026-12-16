package sampling

import (
	"fmt"
	"hash/fnv"
	"math"
	"math/big"
	"regexp"
	"slices"
	"strings"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

// Decision is the result of one policy for one trace.
type Decision string

// Decisions, as the Collector names them.
const (
	Sampled          Decision = "sampled"
	NotSampled       Decision = "not_sampled"
	InvertSampled    Decision = "inverted_sampled"
	InvertNotSampled Decision = "inverted_not_sampled"
	Dropped          Decision = "dropped"
	Skipped          Decision = "skipped" // not simulated (rate limits)
	defaultHashSalt           = "default-hash-seed"
	traceFlagSampled          = 1
)

// notSimulated are policy types that depend on time and rate. The
// simulator cannot replay them faithfully, so it skips them.
var notSimulated = []string{"rate_limiting", "bytes_limiting", "composite"}

type evaluator func(t *Trace) Decision

func (p *Policy) compile() error {
	if slices.Contains(notSimulated, p.Type) {
		p.compiled = func(*Trace) Decision { return Skipped }
		return nil
	}
	mk, ok := builders[p.Type]
	if !ok {
		return fmt.Errorf("unknown policy type %q", p.Type)
	}
	ev, err := mk(p)
	if err != nil {
		return err
	}
	p.compiled = ev
	return nil
}

// Evaluate runs the policy on a trace.
func (p *Policy) Evaluate(t *Trace) Decision { return p.compiled(t) }

func missing(typ string) error { return fmt.Errorf("type %s needs a %s: section", typ, typ) }

var builders map[string]func(p *Policy) (evaluator, error)

func init() {
	builders = map[string]func(p *Policy) (evaluator, error){
		"always_sample":     func(*Policy) (evaluator, error) { return func(*Trace) Decision { return Sampled }, nil },
		"latency":           latency,
		"numeric_attribute": numericAttribute,
		"probabilistic":     probabilistic,
		"status_code":       statusCode,
		"string_attribute":  stringAttribute,
		"boolean_attribute": booleanAttribute,
		"span_count":        spanCount,
		"trace_state":       traceState,
		"trace_flags":       func(*Policy) (evaluator, error) { return traceFlags, nil },
		"ottl_condition":    ottlCondition,
		"and":               and,
		"not":               not,
		"drop":              drop,
	}
}

func yes(b bool) Decision {
	if b {
		return Sampled
	}
	return NotSampled
}

// inverted gives the decision of a policy with invert_match.
func inverted(invert, matched bool) Decision {
	switch {
	case !invert:
		return yes(matched)
	case matched:
		return InvertNotSampled
	}
	return InvertSampled
}

func latency(p *Policy) (evaluator, error) {
	c := p.Latency
	if c == nil {
		return nil, missing(p.Type)
	}
	return func(t *Trace) Decision {
		d := t.DurationMs()
		if c.UpperThresholdMs == 0 {
			return yes(d > c.ThresholdMs)
		}
		return yes(c.ThresholdMs < d && d <= c.UpperThresholdMs)
	}, nil
}

func numericAttribute(p *Policy) (evaluator, error) {
	c := p.NumericAttribute
	if c == nil {
		return nil, missing(p.Type)
	}
	inRange := func(v float64) bool {
		return (c.MinValue == nil || v >= *c.MinValue) && (c.MaxValue == nil || v <= *c.MaxValue)
	}
	return func(t *Trace) Decision {
		return inverted(c.InvertMatch, t.anyAttr(c.Key, func(v *commonpb.AnyValue) bool {
			switch x := v.GetValue().(type) {
			case *commonpb.AnyValue_IntValue:
				return inRange(float64(x.IntValue))
			case *commonpb.AnyValue_DoubleValue:
				return inRange(x.DoubleValue)
			}
			return false
		}))
	}, nil
}

// probabilistic uses the hash of the Collector: FNV-1a 64 of the salt and
// the trace ID, compared with a threshold.
func probabilistic(p *Policy) (evaluator, error) {
	c := p.Probabilistic
	if c == nil {
		return nil, missing(p.Type)
	}
	salt := c.HashSalt
	if salt == "" {
		salt = defaultHashSalt
	}
	threshold := uint64(math.MaxUint64)
	if c.SamplingPercentage < 100 {
		// big.Float as in the Collector: float64 cuts bits off MaxUint64.
		threshold, _ = new(big.Float).Mul(new(big.Float).SetUint64(math.MaxUint64),
			big.NewFloat(max(c.SamplingPercentage, 0)/100)).Uint64()
	}
	return func(t *Trace) Decision {
		h := fnv.New64a()
		_, _ = h.Write([]byte(salt))
		_, _ = h.Write(t.ID)
		return yes(h.Sum64() <= threshold)
	}, nil
}

func statusCode(p *Policy) (evaluator, error) {
	c := p.StatusCode
	if c == nil || len(c.StatusCodes) == 0 {
		return nil, missing(p.Type)
	}
	want := map[tracepb.Status_StatusCode]bool{}
	for _, s := range c.StatusCodes {
		code, ok := map[string]tracepb.Status_StatusCode{
			"OK": tracepb.Status_STATUS_CODE_OK, "ERROR": tracepb.Status_STATUS_CODE_ERROR,
			"UNSET": tracepb.Status_STATUS_CODE_UNSET,
		}[strings.ToUpper(s)]
		if !ok {
			return nil, fmt.Errorf("unknown status code %q: use OK, ERROR or UNSET", s)
		}
		want[code] = true
	}
	return func(t *Trace) Decision {
		return yes(t.anySpan(func(sp *tracepb.Span) bool { return want[sp.GetStatus().GetCode()] }))
	}, nil
}

func stringAttribute(p *Policy) (evaluator, error) {
	c := p.StringAttribute
	if c == nil || c.Key == "" {
		return nil, missing(p.Type)
	}
	match := func(s string) bool { return slices.Contains(c.Values, s) }
	if c.EnabledRegexMatching {
		res := make([]*regexp.Regexp, 0, len(c.Values))
		for _, v := range c.Values {
			re, err := regexp.Compile(v)
			if err != nil {
				return nil, fmt.Errorf("value %q: %w", v, err)
			}
			res = append(res, re)
		}
		match = func(s string) bool {
			return slices.ContainsFunc(res, func(re *regexp.Regexp) bool { return re.MatchString(s) })
		}
	}
	return func(t *Trace) Decision {
		return inverted(c.InvertMatch, t.anyAttr(c.Key, func(v *commonpb.AnyValue) bool {
			s, ok := v.GetValue().(*commonpb.AnyValue_StringValue)
			return ok && match(s.StringValue)
		}))
	}, nil
}

func booleanAttribute(p *Policy) (evaluator, error) {
	c := p.BooleanAttribute
	if c == nil || c.Key == "" {
		return nil, missing(p.Type)
	}
	return func(t *Trace) Decision {
		return inverted(c.InvertMatch, t.anyAttr(c.Key, func(v *commonpb.AnyValue) bool {
			b, ok := v.GetValue().(*commonpb.AnyValue_BoolValue)
			return ok && b.BoolValue == c.Value
		}))
	}, nil
}

func spanCount(p *Policy) (evaluator, error) {
	c := p.SpanCount
	if c == nil {
		return nil, missing(p.Type)
	}
	return func(t *Trace) Decision {
		n := len(t.Spans)
		return yes(n >= c.MinSpans && (c.MaxSpans == 0 || n <= c.MaxSpans))
	}, nil
}

func traceState(p *Policy) (evaluator, error) {
	c := p.TraceState
	if c == nil || c.Key == "" {
		return nil, missing(p.Type)
	}
	return func(t *Trace) Decision {
		return yes(t.anySpan(func(sp *tracepb.Span) bool {
			for _, kv := range strings.Split(sp.GetTraceState(), ",") {
				k, v, _ := strings.Cut(strings.TrimSpace(kv), "=")
				if k == c.Key && slices.Contains(c.Values, v) {
					return true
				}
			}
			return false
		}))
	}, nil
}

func traceFlags(t *Trace) Decision {
	return yes(t.anySpan(func(sp *tracepb.Span) bool { return sp.GetFlags()&traceFlagSampled != 0 }))
}

func compileSubs(subs []*Policy, typ string) error {
	if len(subs) == 0 {
		return missing(typ)
	}
	for _, s := range subs {
		if s == nil {
			return fmt.Errorf("an empty sub-policy in %s", typ)
		}
		if err := s.compile(); err != nil {
			return fmt.Errorf("sub-policy %q: %w", s.Name, err)
		}
	}
	return nil
}

// allSampled is true when every sub-policy samples the trace.
func allSampled(subs []*Policy, t *Trace) bool {
	for _, s := range subs {
		if d := s.Evaluate(t); d != Sampled && d != InvertSampled {
			return false
		}
	}
	return true
}

func and(p *Policy) (evaluator, error) {
	if p.And == nil {
		return nil, missing(p.Type)
	}
	subs := p.And.AndSubPolicy
	if err := compileSubs(subs, p.Type); err != nil {
		return nil, err
	}
	return func(t *Trace) Decision { return yes(allSampled(subs, t)) }, nil
}

func drop(p *Policy) (evaluator, error) {
	if p.Drop == nil {
		return nil, missing(p.Type)
	}
	subs := p.Drop.DropSubPolicy
	if err := compileSubs(subs, p.Type); err != nil {
		return nil, err
	}
	return func(t *Trace) Decision {
		if allSampled(subs, t) {
			return Dropped
		}
		return NotSampled
	}, nil
}

func not(p *Policy) (evaluator, error) {
	if p.Not == nil || p.Not.NotSubPolicy == nil {
		return nil, missing(p.Type)
	}
	sub := p.Not.NotSubPolicy
	if err := compileSubs([]*Policy{sub}, p.Type); err != nil {
		return nil, err
	}
	return func(t *Trace) Decision {
		d := sub.Evaluate(t)
		return yes(d != Sampled && d != InvertSampled)
	}, nil
}

// Final combines the decisions of the top-level policies as the Collector
// does: a drop or an inverted not-sampled decision wins, then a sampled or
// an inverted sampled decision samples the trace.
func Final(ds []Decision) bool {
	if slices.Contains(ds, Dropped) || slices.Contains(ds, InvertNotSampled) {
		return false
	}
	return slices.Contains(ds, Sampled) || slices.Contains(ds, InvertSampled)
}

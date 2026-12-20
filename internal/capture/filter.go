// Package capture implements filter rules, capture sessions with bounded
// buffers, and the always-on live tail per signal.
package capture

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// Rule is one condition of a filter, e.g.
// { field: resource.service.name, op: eq, value: checkout }.
type Rule struct {
	Field  string   `json:"field" yaml:"field"`
	Op     string   `json:"op" yaml:"op"`
	Value  string   `json:"value,omitempty" yaml:"value,omitempty"`
	Values []string `json:"values,omitempty" yaml:"values,omitempty"` // for "in"
}

// opNotRegex matches when no value of the field matches the regex, also
// when the field is missing (like neq).
const opNotRegex = "not_regex"

// Ops lists the supported operators.
var Ops = []string{
	"eq", "neq", "in", "regex", opNotRegex, "prefix", "contains", "exists", "not_exists", opGt, opGte, opLt, opLte, opJSON,
}

// Fields lists the supported fields per signal (besides resource.<key>,
// scope.attributes.<key> and attributes.<key>).
func Fields(s model.Signal) []string {
	common := []string{"service", "type", "error", "scope.name", "scope.version"}
	switch s {
	case model.Traces:
		return append([]string{
			fieldName, "kind", "status.code", "status.message", fieldTraceID, fieldSpanID,
			"parent_span_id", fieldDuration, "event.name",
		}, common...)
	case model.Metrics:
		return append([]string{"metric.name", "metric.type", "metric.unit", "metric.temporality", "value"}, common...)
	case model.Logs:
		return append([]string{
			"severity", "severity_number", "severity_text", "body", "event_name", fieldTraceID, fieldSpanID,
		}, common...)
	case model.Profiles:
		return append([]string{
			fieldName, "sample_type", "sample_unit", "profile_id", "function", "samples", fieldDuration,
			"original_payload_format",
		}, common...)
	}
	return common
}

// accessor extracts the values of a field from an item. An item can have
// several values for a field (e.g. event.name); a rule matches if any does.
type accessor func(*model.View) []any

type compiledRule struct {
	rule    Rule
	get     accessor
	re      *regexp.Regexp
	num     float64
	set     map[string]bool
	isDurMs bool
}

func compileRule(sig model.Signal, r Rule) (*compiledRule, error) {
	r.Field = strings.TrimSpace(r.Field)
	r.Op = strings.ToLower(strings.TrimSpace(r.Op))
	if r.Op == "" {
		r.Op = "eq"
	}
	get, err := fieldAccessor(sig, r.Field)
	if err != nil {
		return nil, err
	}
	cr := &compiledRule{rule: r, get: get, isDurMs: r.Field == fieldDuration}
	switch r.Op {
	case "eq", "neq", "prefix", "contains", "exists", "not_exists", opJSON:
	case "regex", opNotRegex:
		re, err := regexp.Compile(r.Value)
		if err != nil {
			return nil, fmt.Errorf("field %s: bad regex: %w", r.Field, err)
		}
		cr.re = re
	case "in":
		vals := r.Values
		if len(vals) == 0 {
			vals = strings.Split(r.Value, ",")
		}
		cr.set = map[string]bool{}
		for _, v := range vals {
			cr.set[strings.TrimSpace(v)] = true
		}
	case opGt, opGte, opLt, opLte:
		n, err := parseNumber(r.Value, cr.isDurMs)
		if err != nil {
			return nil, fmt.Errorf("field %s: %w", r.Field, err)
		}
		cr.num = n
	default:
		return nil, fmt.Errorf("unknown operator %q", r.Op)
	}
	return cr, nil
}

// parseNumber parses a number; for durations it also accepts "250ms", "2s"
// and returns milliseconds.
func parseNumber(s string, duration bool) (float64, error) {
	s = strings.TrimSpace(s)
	if duration {
		if d, err := time.ParseDuration(s); err == nil {
			return float64(d) / float64(time.Millisecond), nil
		}
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil {
		if duration {
			return 0, fmt.Errorf("value %q is not a duration (e.g. 250ms, 2s) or number of milliseconds", s)
		}
		return 0, fmt.Errorf("value %q is not a number", s)
	}
	return n, nil
}

func (c *compiledRule) match(v *model.View) bool {
	vals := c.get(v)
	switch c.rule.Op {
	case "exists":
		return len(vals) > 0
	case "not_exists":
		return len(vals) == 0
	case "neq":
		for _, x := range vals {
			if str(x) == c.rule.Value {
				return false
			}
		}
		return true
	case opNotRegex:
		for _, x := range vals {
			if c.re.MatchString(str(x)) {
				return false
			}
		}
		return true
	}
	for _, x := range vals {
		if c.matchOne(x) {
			return true
		}
	}
	return false
}

func (c *compiledRule) matchOne(x any) bool {
	switch c.rule.Op {
	case "eq":
		return strings.EqualFold(str(x), c.rule.Value) && (isEnumish(x) || str(x) == c.rule.Value || isBool(x))
	case "in":
		return c.set[str(x)]
	case "regex":
		return c.re.MatchString(str(x))
	case "prefix":
		return strings.HasPrefix(str(x), c.rule.Value)
	case "contains":
		return strings.Contains(str(x), c.rule.Value)
	case opJSON:
		return isJSON(x)
	case opGt, opGte, opLt, opLte:
		return c.matchNum(x)
	}
	return false
}

func (c *compiledRule) matchNum(x any) bool {
	n, ok := num(x)
	if !ok {
		return false
	}
	switch c.rule.Op {
	case "gt":
		return n > c.num
	case opGte:
		return n >= c.num
	case "lt":
		return n < c.num
	default:
		return n <= c.num
	}
}

// enumValue marks values that compare case-insensitively (kinds, types,
// status codes, severity classes).
type enumValue string

func isEnumish(x any) bool { _, ok := x.(enumValue); return ok }
func isBool(x any) bool    { _, ok := x.(bool); return ok }

// isJSON reports whether x is a JSON object or array: a map or list value,
// or a string with JSON text, such as a log body.
func isJSON(x any) bool {
	switch v := x.(type) {
	case map[string]any, []any:
		return true
	case string:
		t := strings.TrimSpace(v)
		return t != "" && (t[0] == '{' || t[0] == '[') && json.Valid([]byte(t))
	}
	return false
}

func str(x any) string {
	switch v := x.(type) {
	case string:
		return v
	case enumValue:
		return string(v)
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64)
	case int64:
		return strconv.FormatInt(v, 10)
	case bool:
		return strconv.FormatBool(v)
	}
	return fmt.Sprint(x)
}

func num(x any) (float64, bool) {
	switch v := x.(type) {
	case float64:
		return v, true
	case int64:
		return float64(v), true
	case string:
		n, err := strconv.ParseFloat(v, 64)
		return n, err == nil
	}
	return 0, false
}

func one(x any) []any { return []any{x} }

func nonEmpty(s string) []any {
	if s == "" {
		return nil
	}
	return []any{s}
}

func attrAccessor(get func(*model.View) []*attrKV, key string) accessor {
	return func(v *model.View) []any {
		for _, kv := range get(v) {
			if kv.GetKey() == key {
				return []any{attrValue(kv)}
			}
		}
		return nil
	}
}

func fieldAccessor(sig model.Signal, field string) (accessor, error) {
	switch {
	case strings.HasPrefix(field, "resource."):
		return attrAccessor(func(v *model.View) []*attrKV { return v.Resource.GetAttributes() },
			strings.TrimPrefix(field, "resource.")), nil
	case strings.HasPrefix(field, "scope.attributes."):
		return attrAccessor(func(v *model.View) []*attrKV { return v.Scope.GetAttributes() },
			strings.TrimPrefix(field, "scope.attributes.")), nil
	case strings.HasPrefix(field, "attributes."):
		return attrAccessor(func(v *model.View) []*attrKV { return v.Attrs }, strings.TrimPrefix(field, "attributes.")), nil
	}
	switch field {
	case "service":
		return func(v *model.View) []any { return nonEmpty(v.Service()) }, nil
	case "type":
		return func(v *model.View) []any { return one(enumValue(v.Type)) }, nil
	case "error":
		return func(v *model.View) []any { return one(v.Error) }, nil
	case "scope.name":
		return func(v *model.View) []any { return nonEmpty(v.Scope.GetName()) }, nil
	case "scope.version":
		return func(v *model.View) []any { return nonEmpty(v.Scope.GetVersion()) }, nil
	}
	if f, ok := signalFields(sig)[field]; ok {
		return f, nil
	}
	return nil, fmt.Errorf("unknown field %q for %s (known: %s, resource.<key>, attributes.<key>, scope.attributes.<key>)",
		field, sig, strings.Join(Fields(sig), ", "))
}

func signalFields(sig model.Signal) map[string]accessor {
	switch sig {
	case model.Traces:
		return map[string]accessor{
			fieldName: func(v *model.View) []any { return one(v.Name) },
			"kind":    func(v *model.View) []any { return one(enumValue(v.Type)) },
			"status.code": func(v *model.View) []any {
				return one(enumValue(strings.TrimPrefix(v.Span().GetStatus().GetCode().String(), "STATUS_CODE_")))
			},
			"status.message": func(v *model.View) []any { return nonEmpty(v.Span().GetStatus().GetMessage()) },
			fieldTraceID:     func(v *model.View) []any { return nonEmpty(hexID(v.Span().GetTraceId())) },
			fieldSpanID:      func(v *model.View) []any { return nonEmpty(hexID(v.Span().GetSpanId())) },
			"parent_span_id": func(v *model.View) []any { return nonEmpty(hexID(v.Span().GetParentSpanId())) },
			fieldDuration: func(v *model.View) []any {
				sp := v.Span()
				if sp.GetEndTimeUnixNano() < sp.GetStartTimeUnixNano() {
					return nil
				}
				return one(float64(sp.GetEndTimeUnixNano()-sp.GetStartTimeUnixNano()) / 1e6)
			},
			"event.name": func(v *model.View) []any {
				out := make([]any, 0, len(v.Span().GetEvents()))
				for _, e := range v.Span().GetEvents() {
					out = append(out, e.GetName())
				}
				return out
			},
		}
	case model.Metrics:
		return map[string]accessor{
			fieldName:            func(v *model.View) []any { return one(v.Name) },
			"metric.name":        func(v *model.View) []any { return one(v.Name) },
			"metric.type":        func(v *model.View) []any { return one(enumValue(v.Type)) },
			"metric.unit":        func(v *model.View) []any { return nonEmpty(v.Metric().GetUnit()) },
			"metric.temporality": func(v *model.View) []any { return nonEmpty(v.Temporality()) },
			"value": func(v *model.View) []any {
				if n, ok := v.NumberValue(); ok {
					return one(n)
				}
				return nil
			},
		}
	case model.Logs:
		return map[string]accessor{
			"severity":        func(v *model.View) []any { return one(enumValue(v.Type)) },
			"severity_number": func(v *model.View) []any { return one(float64(v.Log().GetSeverityNumber())) },
			"severity_text":   func(v *model.View) []any { return nonEmpty(v.Log().GetSeverityText()) },
			"body":            func(v *model.View) []any { return nonEmpty(model.AnyToString(v.Log().GetBody())) },
			fieldName:         func(v *model.View) []any { return nonEmpty(v.Name) },
			"event_name":      func(v *model.View) []any { return nonEmpty(v.Log().GetEventName()) },
			fieldTraceID:      func(v *model.View) []any { return nonEmpty(hexID(v.Log().GetTraceId())) },
			fieldSpanID:       func(v *model.View) []any { return nonEmpty(hexID(v.Log().GetSpanId())) },
		}
	case model.Profiles:
		return profileFields()
	}
	return nil
}

// Filter is a compiled set of rules: all of Match AND at least one of Any
// (when Any is non-empty).
type Filter struct {
	match []*compiledRule
	any   []*compiledRule
}

// Compile validates and compiles the rules of a filter.
func Compile(sig model.Signal, match, anyOf []Rule) (*Filter, error) {
	f := &Filter{}
	for _, r := range match {
		c, err := compileRule(sig, r)
		if err != nil {
			return nil, err
		}
		f.match = append(f.match, c)
	}
	for _, r := range anyOf {
		c, err := compileRule(sig, r)
		if err != nil {
			return nil, err
		}
		f.any = append(f.any, c)
	}
	return f, nil
}

// Match reports whether the item passes the filter. An empty filter
// matches everything.
func (f *Filter) Match(v *model.View) bool {
	for _, r := range f.match {
		if !r.match(v) {
			return false
		}
	}
	if len(f.any) == 0 {
		return true
	}
	for _, r := range f.any {
		if r.match(v) {
			return true
		}
	}
	return false
}

// fieldName and the comparison operators, used in several places.
const (
	fieldName     = "name"
	fieldDuration = "duration"
	fieldSpanID   = "span_id"
	fieldTraceID  = "trace_id"
	opGt          = "gt"
	opJSON        = "json"
	opGte         = "gte"
	opLt          = "lt"
	opLte         = "lte"
)

// FieldValues returns a function that gets the values of a filter field
// (as in Rule.Field) from an item, as strings. It fails for an unknown
// field.
func FieldValues(sig model.Signal, field string) (func(*model.View) []string, error) {
	get, err := fieldAccessor(sig, strings.TrimSpace(field))
	if err != nil {
		return nil, err
	}
	return func(v *model.View) []string {
		vals := get(v)
		out := make([]string, len(vals))
		for i, x := range vals {
			out[i] = str(x)
		}
		return out
	}, nil
}

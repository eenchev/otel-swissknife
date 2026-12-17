// Package checks flags schema and semantic-convention problems in the
// data that passes: a missing service.name, attributes of the wrong type,
// deprecated or badly formed names, invalid ids. It also flags data over
// the configured backend limits (limits.go). It keeps one counter per
// distinct problem.
package checks

import (
	"cmp"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// Rules.
const (
	MissingServiceName = "missing_service_name"
	WrongType          = "wrong_type"
	Deprecated         = "deprecated_name"
	BadName            = "non_standard_name"
	BadMetricName      = "invalid_metric_name"
	InvalidID          = "invalid_id"
)

const (
	maxIssues   = 500 // distinct issues kept per signal
	maxServices = 5   // services listed per issue
)

// Issue is one distinct problem and how often it was seen.
type Issue struct {
	Rule string `json:"rule"`
	// Level is "error" for data that breaks the spec or semantic
	// conventions, "warning" for names that should change, "limit" for
	// data over a backend limit.
	Level string `json:"level"`
	// Where is resource, span, data point, log or metric.
	Where   string `json:"where"`
	Subject string `json:"subject"` // attribute key, metric name or id field
	Detail  string `json:"detail"`
	// Example is the name of the last item that had the problem.
	Example  string   `json:"example"`
	Services []string `json:"services"`
	// Max is the largest size or count seen, for a limit issue.
	Max       int       `json:"max,omitempty"`
	Count     uint64    `json:"count"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
}

// Report lists a signal's issues, most frequent first.
type Report struct {
	Issues []Issue `json:"issues"`
	// Checked is the number of items checked; Overflow counts problems
	// not listed because maxIssues distinct ones were already kept.
	Checked  uint64 `json:"checked"`
	Overflow uint64 `json:"overflow"`
}

// Checker keeps the issues of one signal.
type Checker struct {
	mu       sync.Mutex
	issues   map[string]*Issue
	checked  uint64
	overflow uint64
	// limitHits counts hits per limit rule; Reset keeps it.
	limitHits map[string]uint64
	limits    atomic.Pointer[config.Limits]
}

// New returns an empty checker.
func New() *Checker { return &Checker{issues: map[string]*Issue{}, limitHits: map[string]uint64{}} }

// Session checks the items of one request. Not safe for concurrent use.
type Session struct {
	c       *Checker
	lastRes *resourcepb.Resource
	items   uint64
	size    int // request bytes, uncompressed
	lim     config.Limits
}

// Begin starts checking one request of size bytes (uncompressed).
func (c *Checker) Begin(size int) *Session { return &Session{c: c, size: size, lim: c.Limits()} }

// Done adds the session's item count.
func (s *Session) Done() {
	s.c.mu.Lock()
	s.c.checked += s.items
	s.c.mu.Unlock()
}

// Item checks one item; each resource is checked once per request.
func (s *Session) Item(v *model.View) {
	s.items++
	if s.items == 1 {
		s.limitRequest(v)
	}
	if v.Resource != s.lastRes || s.items == 1 {
		s.lastRes = v.Resource
		s.resource(v)
	}
	s.attrs(v, itemWhere(v.Signal), v.Attrs)
	s.limitItem(v, itemWhere(v.Signal))
	switch v.Signal {
	case model.Traces:
		s.ids(v, v.Span().GetTraceId(), v.Span().GetSpanId(), false)
	case model.Logs:
		s.ids(v, v.Log().GetTraceId(), v.Log().GetSpanId(), true)
	case model.Metrics:
		if !goodMetricName(v.Name) {
			s.add(v, BadMetricName, "metric", v.Name,
				"metric names start with a letter, then up to 254 letters, digits, _ . - /")
		}
	case model.Profiles: // a profile has no ids or name to check
	}
}

func (s *Session) resource(v *model.View) {
	attrs := v.Resource.GetAttributes()
	if val, ok := model.LookupAttr(attrs, "service.name"); !ok || model.AnyToString(val) == "" {
		s.add(v, MissingServiceName, "resource", "service.name",
			"every resource needs service.name; backends show such data as unknown_service")
	}
	s.attrs(v, "resource", attrs)
	s.limitAttrs(v, "resource", attrs, TooManyAttrs, s.lim.MaxAttributes)
}

func (s *Session) attrs(v *model.View, where string, kvs []*commonpb.KeyValue) {
	for _, kv := range kvs {
		k := kv.GetKey()
		if want, ok := attrTypes[k]; ok {
			if got := kind(kv.GetValue()); got != want {
				s.add(v, WrongType, where, k, "should be "+want+", got "+got)
			}
			continue
		}
		if repl, ok := renamed[k]; ok {
			s.add(v, Deprecated, where, k, "deprecated, use "+repl)
			continue
		}
		if !goodAttrName(k) {
			s.add(v, BadName, where, k, "use lower case, dot-separated namespaces and snake_case")
		}
	}
}

func (s *Session) ids(v *model.View, trace, span []byte, optional bool) {
	if optional && len(trace) == 0 && len(span) == 0 {
		return
	}
	if len(trace) != 16 || allZero(trace) {
		s.add(v, InvalidID, s.where(v), "trace_id", "must be 16 bytes and not all zero")
	}
	if len(span) != 8 || allZero(span) {
		s.add(v, InvalidID, s.where(v), "span_id", "must be 8 bytes and not all zero")
	}
}

func (*Session) where(v *model.View) string { return itemWhere(v.Signal) }

func itemWhere(s model.Signal) string {
	switch s {
	case model.Metrics:
		return "data point"
	case model.Logs:
		return "log"
	case model.Profiles:
		return "profile"
	default:
		return "span"
	}
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

func kind(v *commonpb.AnyValue) string {
	switch v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return tString
	case *commonpb.AnyValue_IntValue:
		return tInt
	case *commonpb.AnyValue_DoubleValue:
		return tDouble
	case *commonpb.AnyValue_BoolValue:
		return tBool
	case *commonpb.AnyValue_ArrayValue:
		return "array"
	case *commonpb.AnyValue_KvlistValue:
		return "map"
	case *commonpb.AnyValue_BytesValue:
		return "bytes"
	}
	return "empty"
}

func level(rule string) string {
	switch {
	case rule == Deprecated || rule == BadName:
		return "warning"
	case slices.Contains(LimitRules, rule):
		return "limit"
	}
	return "error"
}

func (s *Session) add(v *model.View, rule, where, subject, detail string) {
	s.addMax(v, rule, where, subject, detail, 0)
}

// addMax adds one issue; size is the size or count seen, for limit rules.
func (s *Session) addMax(v *model.View, rule, where, subject, detail string, size int) {
	c := s.c
	key := rule + "\x00" + where + "\x00" + subject + "\x00" + detail
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if size > 0 {
		c.limitHits[rule]++
	}
	is, ok := c.issues[key]
	if !ok {
		if len(c.issues) >= maxIssues {
			c.overflow++
			return
		}
		is = &Issue{
			Rule: rule, Level: level(rule), Where: where, Subject: subject, Detail: detail, FirstSeen: now,
		}
		c.issues[key] = is
	}
	is.Count++
	is.Max = max(is.Max, size)
	is.LastSeen = now
	is.Example = v.Name
	if svc := v.Service(); svc != "" && len(is.Services) < maxServices && !slices.Contains(is.Services, svc) {
		is.Services = append(is.Services, svc)
	}
}

// Report returns the issues, most frequent first.
func (c *Checker) Report() Report {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := Report{Issues: make([]Issue, 0, len(c.issues)), Checked: c.checked, Overflow: c.overflow}
	for _, is := range c.issues {
		cp := *is
		cp.Services = slices.Clone(is.Services)
		out.Issues = append(out.Issues, cp)
	}
	slices.SortFunc(out.Issues, func(a, b Issue) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Subject, b.Subject), cmp.Compare(a.Rule, b.Rule))
	})
	return out
}

// Reset forgets all issues.
func (c *Checker) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.issues, c.checked, c.overflow = map[string]*Issue{}, 0, 0
}

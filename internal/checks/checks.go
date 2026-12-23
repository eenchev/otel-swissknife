// Package checks flags schema and semantic-convention problems in the
// data that passes: a missing service.name, attributes of the wrong type,
// deprecated or badly formed names, invalid ids. It also flags data over
// the configured backend limits (limits.go). It keeps one counter per
// distinct problem.
package checks

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/findings"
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

// CheckRules lists the schema and semantic-convention rules in a fixed
// order.
var CheckRules = []string{MissingServiceName, WrongType, Deprecated, BadName, BadMetricName, InvalidID}

const (
	maxIssues = 500 // distinct issues kept per signal
)

// Issue is one distinct problem and how often it was seen.
type Issue struct {
	Signal model.Signal `json:"signal"`
	Rule   string       `json:"rule"`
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
	// Cause is the attribute that makes the most series, for a metric with
	// too many series.
	Cause string `json:"cause,omitempty"`
	// Max is the largest size or count seen, for a limit issue.
	Max       int       `json:"max,omitempty"`
	Count     uint64    `json:"count"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
}

// Report lists the issues of one signal or of all, most frequent first.
type Report struct {
	Issues []Issue `json:"issues"`
	// Checked is the number of items checked; Overflow counts problems
	// not listed because maxIssues distinct ones were already kept.
	Checked  uint64 `json:"checked"`
	Overflow uint64 `json:"overflow"`
	// ResetAt is the logical reset of Main: it hides the rows last seen
	// before it. The counts of a row seen again stay whole.
	ResetAt *time.Time `json:"reset_at,omitempty"`
}

// Checker keeps the issues of all signals.
type Checker struct {
	mu      sync.Mutex
	issues  findings.Table[string, Issue]
	checked map[model.Signal]uint64
	// hits counts the hits per signal and rule; Reset keeps it.
	hits   map[model.Signal]map[string]uint64
	limits atomic.Pointer[config.Limits]
	window *window
}

// New returns an empty checker.
func New() *Checker {
	return &Checker{
		issues: findings.New[string, Issue](maxIssues), checked: map[model.Signal]uint64{},
		hits: map[model.Signal]map[string]uint64{}, window: &window{rows: maxWindowMetrics},
	}
}

// Session checks the items of one request. Not safe for concurrent use.
type Session struct {
	c       *Checker
	sig     model.Signal
	lastRes *resourcepb.Resource
	items   uint64
	size    int // request bytes, uncompressed
	lim     config.Limits
	// resHashes are of the attributes of lastRes; nil before the first use.
	resHashes []attrHash
}

// Begin starts checking one request of size bytes (uncompressed).
func (c *Checker) Begin(size int) *Session { return &Session{c: c, size: size, lim: c.Limits()} }

// Done adds the session's item count.
func (s *Session) Done() {
	s.c.mu.Lock()
	s.c.checked[s.sig] += s.items
	s.c.mu.Unlock()
}

// Item checks one item; each resource is checked once per request.
func (s *Session) Item(v *model.View) {
	s.items++
	if s.items == 1 {
		s.sig = v.Signal
		s.limitRequest(v)
	}
	if v.Resource != s.lastRes || s.items == 1 {
		s.lastRes, s.resHashes = v.Resource, nil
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

// Level is the level of a rule: error, warning or limit.
func Level(rule string) string {
	switch {
	case rule == Deprecated || rule == BadName:
		return "warning"
	case slices.Contains(LimitRules, rule):
		return "limit"
	}
	return "error"
}

func (s *Session) add(v *model.View, rule, where, subject, detail string) {
	s.addIssue(v, hit{rule: rule, where: where, subject: subject, detail: detail})
}

// addMax adds one issue; size is the size or count seen, for limit rules.
func (s *Session) addMax(v *model.View, rule, where, subject, detail string, size int) {
	s.addIssue(v, hit{rule: rule, where: where, subject: subject, detail: detail, size: size})
}

// hit is one problem of one item. size and cause are not part of the key
// of its issue.
type hit struct {
	rule, where, subject, detail, cause string
	size                                int
}

func (s *Session) addIssue(v *model.View, h hit) {
	c := s.c
	key := string(v.Signal) + "\x00" + h.rule + "\x00" + h.where + "\x00" + h.subject + "\x00" + h.detail
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hits[v.Signal] == nil {
		c.hits[v.Signal] = map[string]uint64{}
	}
	c.hits[v.Signal][h.rule]++
	is := c.issues.Row(key, 1, func() *Issue {
		return &Issue{
			Signal: v.Signal, Rule: h.rule, Level: Level(h.rule), Where: h.where, Subject: strings.Clone(h.subject),
			Detail: h.detail, FirstSeen: now,
		}
	})
	if is == nil {
		return
	}
	is.Count++
	is.Max = max(is.Max, h.size)
	is.Cause = h.cause
	is.LastSeen = now
	findings.Keep(&is.Example, v.Name)
	is.Services = findings.AddService(is.Services, v.Service())
}

// Report returns the issues of sig, or of all signals when sig is "",
// most frequent first.
func (c *Checker) Report(sig model.Signal) Report {
	c.mu.Lock()
	defer c.mu.Unlock()
	issues := c.issues.Rows(func(is *Issue) bool { return sig == "" || is.Signal == sig },
		func(is Issue) Issue { is.Services = slices.Clone(is.Services); return is },
		func(a, b Issue) int {
			return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Subject, b.Subject), cmp.Compare(a.Rule, b.Rule))
		})
	return Report{Issues: issues, Checked: count(c.checked, sig), Overflow: c.issues.Overflow()}
}

// count is the count of sig, or the sum of all when sig is "".
func count(m map[model.Signal]uint64, sig model.Signal) uint64 {
	if sig != "" {
		return m[sig]
	}
	var n uint64
	for _, v := range m {
		n += v
	}
	return n
}

// Reset forgets the issues of sig, or all issues when sig is "". The
// cardinality limits count from 0 again.
func (c *Checker) Reset(sig model.Signal) {
	if sig == "" || sig == model.Metrics {
		c.window.reset()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if sig == "" {
		c.issues.Reset()
		c.checked = map[model.Signal]uint64{}
		return
	}
	c.issues.Remove(func(is *Issue) bool { return is.Signal == sig })
	delete(c.checked, sig)
}

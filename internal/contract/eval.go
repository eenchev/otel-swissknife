package contract

import (
	"cmp"
	"errors"
	"fmt"
	"hash/maphash"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/semconv"
)

// Rule status values.
const (
	StatusPass = "pass"
	StatusFail = "fail"
	// StatusSkip is a rule whose signal is not in the input.
	StatusSkip = "skip"
)

const (
	maxProblems = 20      // distinct problems listed per rule
	maxDistinct = 100_000 // distinct values counted per cardinality group
)

// Item is one item to check, with where it came from.
type Item struct {
	View *model.View
	// Seq is the capture sequence number, 0 for an item from a file.
	Seq uint64
	// Source names the file or capture of the item.
	Source string
	// req is the export request of the item, for `contract fixture`.
	req proto.Message
}

// Violation is one problem of one item, or of a cardinality limit.
type Violation struct {
	Check   string `json:"check"` // require, forbid, type, allow, expect, cardinality, min_items
	Field   string `json:"field,omitempty"`
	Detail  string `json:"detail"`
	Item    string `json:"item,omitempty"` // item name
	Service string `json:"service,omitempty"`
	Seq     uint64 `json:"seq,omitempty"`
	TraceID string `json:"trace_id,omitempty"`
	Source  string `json:"source,omitempty"`
}

// RuleResult is the result of one rule.
type RuleResult struct {
	Name        string       `json:"name"`
	Description string       `json:"description,omitempty"`
	Signal      model.Signal `json:"signal"`
	Severity    string       `json:"severity"`
	Status      string       `json:"status"`
	// Checked counts the items that the rule selected; Failed counts the
	// items with a violation.
	Checked    int `json:"checked"`
	Failed     int `json:"failed"`
	Violations int `json:"violations"`
	// Known counts the violations that the baseline has. They do not fail
	// the rule.
	Known int `json:"known,omitempty"`
	// Problems are the distinct problems (check and field), each with its
	// first violation as the example and a count.
	Problems []Problem `json:"problems"`
	index    map[string]int
	known    map[string]bool
}

// Problem is one distinct problem of a rule: the first violation, and
// how many violations have the same check and field.
type Problem struct {
	Violation
	Count int `json:"count"`
}

// Result is the result of a contract.
type Result struct {
	Contract string `json:"contract"`
	// Passed is false when an error rule failed.
	Passed   bool         `json:"passed"`
	Items    int          `json:"items"`
	Errors   int          `json:"errors"`   // failed error rules
	Warnings int          `json:"warnings"` // failed warning rules
	Rules    []RuleResult `json:"rules"`
	// File is the contract file, for the SARIF locations.
	File string `json:"-"`
}

type getter = func(*model.View) []string

type check struct {
	kind, field, want string
	get               getter
	filter            *capture.Filter
}

type limit struct {
	Limit
	get, per getter
}

type compiled struct {
	rule   *Rule
	when   *capture.Filter
	checks []check
	allow  map[string][]string // attribute group -> patterns
	limits []limit
	// regOpts are the options of the registry check.
	regOpts semconv.Options
}

func compile(r *Rule) (*compiled, error) {
	if err := validateRule(r); err != nil {
		return nil, err
	}
	when, err := capture.Compile(r.Signal, r.When, nil)
	if err != nil {
		return nil, fmt.Errorf("when: %w", err)
	}
	c := &compiled{rule: r, when: when, allow: map[string][]string{}}
	if err := c.addFieldChecks(); err != nil {
		return nil, err
	}
	for _, p := range r.Allow {
		g := attrGroup(p)
		c.allow[g] = append(c.allow[g], strings.TrimPrefix(p, g))
	}
	for _, l := range r.Cardinality {
		cl, err := compileLimit(r.Signal, l)
		if err != nil {
			return nil, err
		}
		c.limits = append(c.limits, cl)
	}
	if r.Registry != nil {
		opts, err := registryOptions(r)
		if err != nil {
			return nil, err
		}
		c.regOpts = opts
	}
	return c, nil
}

// registryOptions are the options of the registry check of a rule.
func registryOptions(r *Rule) (semconv.Options, error) {
	rr := r.Registry
	o := semconv.Options{Strict: rr.Strict, Recommended: rr.Recommended}
	if rr.Span == "" {
		return o, nil
	}
	if r.Signal != model.Traces {
		return o, errors.New("registry: span applies only to a traces rule")
	}
	if o.Span = r.reg.Span(rr.Span); o.Span == nil {
		return o, fmt.Errorf("registry: the registry has no span %q%s", rr.Span, spanHint(r.reg))
	}
	return o, nil
}

// spanHint names some span definitions of the registry.
func spanHint(reg *semconv.Registry) string {
	ids := reg.SpanIDs()
	if len(ids) == 0 {
		return "; it has no span definitions"
	}
	if len(ids) > 5 {
		ids = append(ids[:5], "...")
	}
	return "; it has " + strings.Join(ids, ", ")
}

func (c *compiled) addFieldChecks() error {
	r := c.rule
	add := func(kind string, rule capture.Rule, want string) error {
		f, err := capture.Compile(r.Signal, []capture.Rule{rule}, nil)
		if err != nil {
			return fmt.Errorf("%s: %w", kind, err)
		}
		get, _ := capture.FieldValues(r.Signal, rule.Field)
		c.checks = append(c.checks, check{kind: kind, field: rule.Field, want: want, get: get, filter: f})
		return nil
	}
	for _, f := range r.Require {
		if err := add("require", capture.Rule{Field: f, Op: "exists"}, "is required"); err != nil {
			return err
		}
	}
	for _, f := range r.Forbid {
		if err := add("forbid", capture.Rule{Field: f, Op: "not_exists"}, "is not allowed"); err != nil {
			return err
		}
	}
	for _, e := range r.Expect {
		if err := add("expect", e, describe(e)); err != nil {
			return err
		}
	}
	for _, f := range slices.Sorted(maps.Keys(r.Types)) {
		c.checks = append(c.checks, check{kind: "type", field: f, want: r.Types[f]})
	}
	return nil
}

func compileLimit(sig model.Signal, l Limit) (limit, error) {
	out := limit{Limit: l}
	if l.Field == fieldSeries {
		out.get = seriesKey
	} else {
		get, err := capture.FieldValues(sig, l.Field)
		if err != nil {
			return out, fmt.Errorf("cardinality: %w", err)
		}
		out.get = get
	}
	if l.Per != "" {
		per, err := capture.FieldValues(sig, l.Per)
		if err != nil {
			return out, fmt.Errorf("cardinality per: %w", err)
		}
		out.per = per
	}
	return out, nil
}

func describe(r capture.Rule) string {
	op := cmp.Or(r.Op, "eq")
	switch op {
	case "exists", "not_exists", "json":
		return op
	case "in":
		vals := r.Values
		if len(vals) == 0 {
			vals = strings.Split(r.Value, ",")
		}
		return "in [" + strings.Join(vals, ", ") + "]"
	}
	return op + " " + r.Value
}

var seed = maphash.MakeSeed()

// seriesKey hashes the item name, resource and item attributes.
func seriesKey(v *model.View) []string {
	parts := make([]string, 0, 3)
	parts = append(parts, v.Name)
	for _, kvs := range [][]*commonpb.KeyValue{v.Resource.GetAttributes(), v.Attrs} {
		set := make([]string, 0, len(kvs))
		for _, kv := range kvs {
			set = append(set, kv.GetKey()+"="+model.AnyToString(kv.GetValue()))
		}
		slices.Sort(set)
		parts = append(parts, strings.Join(set, "\x00"))
	}
	return []string{strconv.FormatUint(maphash.String(seed, strings.Join(parts, "\x01")), 16)}
}

// Check runs the contract on the items. Items of other signals than a
// rule's are not checked by that rule.
func Check(c *Contract, items []Item) (Result, error) {
	return CheckWith(c, items, nil)
}

// CheckWith is Check with a baseline: the problems that the baseline has
// are counted as known and do not fail a rule. The baseline can be nil.
func CheckWith(c *Contract, items []Item, b *Baseline) (Result, error) {
	res := Result{Contract: c.Name, Passed: true, Items: len(items), Rules: make([]RuleResult, 0, len(c.Rules))}
	seen := map[model.Signal]bool{}
	for _, it := range items {
		seen[it.View.Signal] = true
	}
	for i := range c.Rules {
		cr, err := compile(&c.Rules[i])
		if err != nil {
			return Result{}, fmt.Errorf("rule %q: %w", c.Rules[i].Name, err)
		}
		rr := cr.run(items, seen[cr.rule.Signal], b.forRule(c.Name, cr.rule.Name))
		if rr.Status == StatusFail {
			if rr.Severity == SevError {
				res.Errors++
				res.Passed = false
			} else {
				res.Warnings++
			}
		}
		res.Rules = append(res.Rules, rr)
	}
	return res, nil
}

func (c *compiled) run(items []Item, present bool, known map[string]bool) RuleResult {
	r := c.rule
	rr := RuleResult{
		Name: r.Name, Description: r.Description, Signal: r.Signal, Severity: r.Severity,
		Problems: []Problem{}, index: map[string]int{}, known: known,
	}
	groups := make([]map[string]map[string]struct{}, len(c.limits))
	for i := range groups {
		groups[i] = map[string]map[string]struct{}{}
	}
	for _, it := range items {
		if it.View.Signal != r.Signal || !c.when.Match(it.View) {
			continue
		}
		rr.Checked++
		if rr.add(c.checkItem(it)...) > 0 {
			rr.Failed++
		}
		for i, l := range c.limits {
			l.count(groups[i], it.View)
		}
	}
	for i, l := range c.limits {
		rr.add(l.violations(groups[i])...)
	}
	if rr.Checked < r.MinItems {
		rr.add(Violation{
			Check: "min_items", Detail: fmt.Sprintf("%d items match, want at least %d", rr.Checked, r.MinItems),
		})
	}
	switch {
	case rr.Violations > 0:
		rr.Status = StatusFail
	case !present:
		rr.Status = StatusSkip
	default:
		rr.Status = StatusPass
	}
	return rr
}

// add adds the violations that the baseline does not have, and gives
// their count.
func (rr *RuleResult) add(vs ...Violation) int {
	n := 0
	for _, v := range vs {
		key := problemKey(v)
		if rr.known[key] {
			rr.Known++
			continue
		}
		n++
		if i, ok := rr.index[key]; ok {
			rr.Problems[i].Count++
		} else if len(rr.Problems) < maxProblems {
			rr.index[key] = len(rr.Problems)
			rr.Problems = append(rr.Problems, Problem{Violation: v, Count: 1})
		}
	}
	rr.Violations += n
	return n
}

// problemKey is the key of a problem: the check and the field, and the
// item for a cardinality check.
func problemKey(v Violation) string {
	key := v.Check + "\x00" + v.Field
	if v.Check == "cardinality" {
		key += "\x00" + v.Item
	}
	return key
}

func (c *compiled) checkItem(it Item) []Violation {
	var out []Violation
	v := it.View
	for _, ch := range c.checks {
		if d, ok := ch.test(v); !ok {
			out = append(out, violation(it, ch.kind, ch.field, d))
		}
	}
	if reg := c.rule.reg; reg != nil {
		reg.Check(v, c.regOpts, func(check, field, detail string) {
			out = append(out, violation(it, check, field, detail))
		})
	}
	for _, g := range attrGroups {
		pats := c.allow[g]
		if len(pats) == 0 {
			continue
		}
		for _, kv := range groupAttrs(v, g) {
			if !matchAny(pats, kv.GetKey()) {
				out = append(out, violation(it, "allow", g+kv.GetKey(), "is not in the allow list"))
			}
		}
	}
	return out
}

func (ch check) test(v *model.View) (string, bool) {
	if ch.kind == "type" {
		g := attrGroup(ch.field)
		val, ok := model.LookupAttr(groupAttrs(v, g), strings.TrimPrefix(ch.field, g))
		if !ok {
			return "", true
		}
		got := kind(val)
		return "has type " + got + ", want " + ch.want, got == ch.want
	}
	if ch.filter.Match(v) {
		return "", true
	}
	if ch.kind == "expect" {
		got := ch.get(v)
		if len(got) == 0 {
			return "is missing, want " + ch.want, false
		}
		return fmt.Sprintf("is %q, want %s", strings.Join(got, ", "), ch.want), false
	}
	return ch.want, false
}

func violation(it Item, check, field, detail string) Violation {
	return Violation{
		Check: check, Field: field, Detail: detail, Item: it.View.Name, Service: it.View.Service(),
		Seq: it.Seq, TraceID: it.View.TraceID(), Source: it.Source,
	}
}

func groupAttrs(v *model.View, group string) []*commonpb.KeyValue {
	switch group {
	case "resource.":
		return v.Resource.GetAttributes()
	case "scope.attributes.":
		return v.Scope.GetAttributes()
	}
	return v.Attrs
}

func matchAny(pats []string, key string) bool {
	for _, p := range pats {
		if ok, _ := path.Match(p, key); ok {
			return true
		}
	}
	return false
}

func (l limit) count(groups map[string]map[string]struct{}, v *model.View) {
	key := ""
	if l.per != nil {
		key = strings.Join(l.per(v), ",")
	}
	set := groups[key]
	if set == nil {
		set = map[string]struct{}{}
		groups[key] = set
	}
	for _, x := range l.get(v) {
		if len(set) >= maxDistinct {
			return
		}
		set[x] = struct{}{}
	}
}

func (l limit) violations(groups map[string]map[string]struct{}) []Violation {
	var out []Violation
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		n := len(groups[key])
		if n <= l.Max {
			continue
		}
		d := fmt.Sprintf("has %d distinct values, max %d", n, l.Max)
		if n >= maxDistinct {
			d = fmt.Sprintf("has %d or more distinct values, max %d", n, l.Max)
		}
		v := Violation{Check: "cardinality", Field: l.Field, Detail: d}
		if l.per != nil {
			v.Detail += " (" + l.Per + "=" + key + ")"
			v.Item = key
		}
		out = append(out, v)
	}
	return out
}

func kind(v *commonpb.AnyValue) string {
	switch v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return "string"
	case *commonpb.AnyValue_IntValue:
		return "int"
	case *commonpb.AnyValue_DoubleValue:
		return "double"
	case *commonpb.AnyValue_BoolValue:
		return "bool"
	case *commonpb.AnyValue_ArrayValue:
		return "array"
	case *commonpb.AnyValue_KvlistValue:
		return "map"
	case *commonpb.AnyValue_BytesValue:
		return "bytes"
	}
	return "empty"
}

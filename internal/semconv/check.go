package semconv

import (
	"fmt"
	"slices"
	"strings"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// Checks that Check reports.
const (
	CheckType       = "type"
	CheckDeprecated = "deprecated"
	CheckUnknown    = "unknown"
	CheckEnum       = "enum"
	CheckInstrument = "instrument"
	CheckUnit       = "unit"
	CheckRequired   = "require"
	CheckRecommend  = "recommended"
	CheckKind       = "kind"
)

// Options tell what Check reports.
type Options struct {
	// Strict also reports attributes that are not in the registry and
	// enum values that are not members.
	Strict bool
	// Recommended also reports missing recommended attributes.
	Recommended bool
	// Span checks each span against this span definition: its kind and
	// its required (and, with Recommended, recommended) attributes.
	Span *Span
}

// Report is called for each problem: the check, the field (such as
// attributes.http.method) and the detail.
type Report func(check, field, detail string)

// Check checks one item against the registry.
func (r *Registry) Check(v *model.View, o Options, report Report) {
	groups := []struct {
		prefix string
		kvs    []*commonpb.KeyValue
	}{
		{"resource.", v.Resource.GetAttributes()},
		{"scope.attributes.", v.Scope.GetAttributes()},
		{"attributes.", v.Attrs},
	}
	for _, g := range groups {
		for _, kv := range g.kvs {
			r.checkAttr(g.prefix, kv, o.Strict, report)
		}
	}
	switch v.Signal {
	case model.Metrics:
		r.checkMetric(v, o, report)
	case model.Logs:
		if e := r.Events[v.Log().GetEventName()]; e != nil {
			required(e.Attrs, v.Attrs, "event "+e.Name, o.Recommended, report)
		}
	case model.Traces:
		for _, ev := range v.Span().GetEvents() {
			if e := r.Events[ev.GetName()]; e != nil {
				required(e.Attrs, ev.GetAttributes(), "event "+e.Name, o.Recommended, report)
			}
		}
		if o.Span != nil {
			checkSpan(v, o, report)
		}
	case model.Profiles:
	}
}

func (r *Registry) checkAttr(prefix string, kv *commonpb.KeyValue, strict bool, report Report) {
	key := kv.GetKey()
	field := prefix + key
	a := r.Lookup(key)
	if a == nil {
		if strict {
			report(CheckUnknown, field, "is not in the registry")
		}
		return
	}
	if a.Deprecated != "" {
		report(CheckDeprecated, field, "is deprecated: "+a.Deprecated)
	}
	want := a.valueKind()
	if got := kindOf(kv.GetValue()); want != "" && got != want {
		report(CheckType, field, fmt.Sprintf("has type %s, want %s", got, want))
		return
	}
	if strict && a.Type == "enum" && len(a.Members) > 0 {
		val := model.AnyToString(kv.GetValue())
		if !slices.Contains(a.Members, val) {
			report(CheckEnum, field, fmt.Sprintf("%q is not one of %s", val, strings.Join(a.Members, ", ")))
		}
	}
}

// kindString is the string value kind.
const kindString = "string"

// valueKind is the OTLP value kind of the attribute, or "" for any.
func (a *Attribute) valueKind() string {
	switch t := a.Type; t {
	case kindString, "int", "double":
		return t
	case "boolean":
		return "bool"
	case "enum":
		for _, m := range a.Members {
			if !isInt(m) {
				return kindString
			}
		}
		if len(a.Members) > 0 {
			return "int"
		}
		return kindString
	}
	if strings.HasSuffix(a.Type, "[]") {
		return "array"
	}
	return ""
}

func isInt(s string) bool {
	if s == "" {
		return false
	}
	for i, c := range s {
		if (c < '0' || c > '9') && (i > 0 || c != '-') {
			return false
		}
	}
	return true
}

// checkSpan checks a span against a span definition.
func checkSpan(v *model.View, o Options, report Report) {
	by := "span " + o.Span.ID
	if want := o.Span.Kind; want != "" && v.Type != want {
		report(CheckKind, "kind", fmt.Sprintf("is %s, want %s for %s", v.Type, want, by))
	}
	required(o.Span.Attrs, v.Attrs, by, o.Recommended, report)
}

func (r *Registry) checkMetric(v *model.View, o Options, report Report) {
	m := r.Metrics[v.Name]
	if m == nil {
		return
	}
	got := v.Type
	if got == "sum" {
		if v.Metric().GetSum().GetIsMonotonic() {
			got = "counter"
		} else {
			got = "updowncounter"
		}
	}
	if !instrumentMatches(m.Instrument, got) {
		report(CheckInstrument, "metric.type", fmt.Sprintf("is %s, want %s", got, m.Instrument))
	}
	if unit := v.Metric().GetUnit(); m.Unit != "" && unit != m.Unit {
		report(CheckUnit, "metric.unit", fmt.Sprintf("is %q, want %q", unit, m.Unit))
	}
	required(m.Attrs, v.Attrs, "metric "+m.Name, o.Recommended, report)
}

func instrumentMatches(want, got string) bool {
	switch want {
	case "histogram":
		return got == "histogram" || got == "exponential_histogram"
	case "":
		return true
	}
	return want == got
}

// required reports the missing required attributes, and with recommended
// also the missing recommended ones.
func required(refs []Ref, kvs []*commonpb.KeyValue, by string, recommended bool, report Report) {
	for _, ref := range refs {
		check, text := CheckRequired, "is required by "
		switch {
		case ref.Level == LevelRecommended && recommended:
			check, text = CheckRecommend, "is recommended by "
		case ref.Level != LevelRequired:
			continue
		}
		if _, ok := model.LookupAttr(kvs, ref.Key); !ok {
			report(check, "attributes."+ref.Key, text+by)
		}
	}
}

func kindOf(v *commonpb.AnyValue) string {
	switch v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return kindString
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

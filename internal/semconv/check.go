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
)

// Report is called for each problem: the check, the field (such as
// attributes.http.method) and the detail.
type Report func(check, field, detail string)

// Check checks one item against the registry. Strict also reports
// attributes that are not in the registry and enum values that are not
// members.
func (r *Registry) Check(v *model.View, strict bool, report Report) {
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
			r.checkAttr(g.prefix, kv, strict, report)
		}
	}
	switch v.Signal {
	case model.Metrics:
		r.checkMetric(v, report)
	case model.Logs:
		if e := r.Events[v.Log().GetEventName()]; e != nil {
			required(e.Attrs, v.Attrs, "event "+e.Name, report)
		}
	case model.Traces:
		for _, ev := range v.Span().GetEvents() {
			if e := r.Events[ev.GetName()]; e != nil {
				required(e.Attrs, ev.GetAttributes(), "event "+e.Name, report)
			}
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

func (r *Registry) checkMetric(v *model.View, report Report) {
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
	required(m.Attrs, v.Attrs, "metric "+m.Name, report)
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

func required(refs []Ref, kvs []*commonpb.KeyValue, by string, report Report) {
	for _, ref := range refs {
		if ref.Level != LevelRequired {
			continue
		}
		if _, ok := model.LookupAttr(kvs, ref.Key); !ok {
			report(CheckRequired, "attributes."+ref.Key, "is required by "+by)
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

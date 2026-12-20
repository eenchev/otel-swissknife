package spanmetrics

import (
	"maps"
	"slices"
)

// order is the named columns of a table: the default dimensions, then
// the named dimensions of the base and the extra list.
func (m *matcher) order(extra dimList) []string {
	out := slices.Clone(m.defaults)
	if len(m.st.IncludeInstrumentationScope) > 0 {
		out = append(out, DimScopeName, DimScopeVersion)
	}
	if m.st.EnableMetricsSamplingMethod {
		out = append(out, DimSamplingMethod)
	}
	for _, l := range []dimList{m.base, extra} {
		for _, d := range l.named {
			out = append(out, d.Name)
		}
	}
	return out
}

// labels are the dimensions of a span (or of one of its events), in the
// order of the connector's key.
func (m *matcher) labels(sp *Span, extra dimList, ev *Event) []label {
	out := make([]label, 0, len(m.defaults)+4)
	for _, d := range m.defaults {
		switch d {
		case DimService:
			out = append(out, label{name: d, value: str(sp.Resource[DimService])})
		case DimName:
			out = append(out, label{name: d, value: sp.Name})
		case DimKind:
			out = append(out, label{name: d, value: spanKind(sp.Kind)})
		case DimStatus:
			out = append(out, label{name: d, value: statusCode(sp.Status)})
		case DimInstance:
			out = append(out, label{name: d, value: InstanceID})
		}
	}
	out = append(out, m.optional(sp)...)
	add := func(n, v string) { out = append(out, label{name: n, value: v}) }
	match(m.base, sp, ev, add)
	match(extra, sp, ev, add)
	return out
}

// optional are the scope and sampling method dimensions. The connector
// does not put the scope in the series key, so the scope labels are
// attribute only.
func (m *matcher) optional(sp *Span) []label {
	var out []label
	if sp.ScopeName != "" && slices.Contains(m.st.IncludeInstrumentationScope, sp.ScopeName) {
		out = append(out, label{name: DimScopeName, value: sp.ScopeName, attrOnly: true})
		if sp.ScopeVersion != "" {
			out = append(out, label{name: DimScopeVersion, value: sp.ScopeVersion, attrOnly: true})
		}
	}
	if m.st.EnableMetricsSamplingMethod {
		v := "counted"
		if _, adjusted := adjustedCount(sp.TraceState); adjusted {
			v = "extrapolated"
		}
		out = append(out, label{name: DimSamplingMethod, value: v})
	}
	return out
}

// match finds the values of the dimensions as the connector does: a
// named dimension looks in the span, then the event, then the resource,
// then takes its default. Globs match the span attributes by sorted key,
// then the event and resource attributes that the span does not have.
func match(d dimList, sp *Span, ev *Event, f func(name, value string)) {
	var evAttrs map[string]any
	if ev != nil {
		evAttrs = ev.Attrs
	}
	for _, dim := range d.named {
		if v, ok := lookup(dim.Name, sp.Attrs, evAttrs, sp.Resource); ok {
			f(dim.Name, str(v))
		} else if dim.Default != nil {
			f(dim.Name, *dim.Default)
		}
	}
	if len(d.globs) == 0 {
		return
	}
	matchGlobs(d, sp.Attrs, nil, f)
	rest := maps.Clone(sp.Resource)
	if rest == nil {
		rest = map[string]any{}
	}
	maps.Copy(rest, evAttrs)
	matchGlobs(d, rest, sp.Attrs, f)
}

// matchGlobs calls f for each attribute, by sorted key, that a glob
// matches and that skip does not have.
func matchGlobs(d dimList, attrs, skip map[string]any, f func(name, value string)) {
	for _, k := range slices.Sorted(maps.Keys(attrs)) {
		if _, ok := skip[k]; ok {
			continue
		}
		for _, g := range d.globs {
			if g.Match(k) {
				f(k, str(attrs[k]))
				break
			}
		}
	}
}

func lookup(name string, attrs ...map[string]any) (any, bool) {
	for _, m := range attrs {
		if v, ok := m[name]; ok {
			return v, true
		}
	}
	return nil, false
}

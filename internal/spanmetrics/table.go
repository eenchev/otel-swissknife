package spanmetrics

import (
	"cmp"
	"slices"
	"strings"
)

// label is one dimension of a data point. An attribute-only label is
// not part of the series key of the connector.
type label struct {
	name, value string
	attrOnly    bool
}

// table collects the series of one metric.
type table struct {
	metric string
	order  []string // the named dimensions, in config order
	series map[string]*Series
	labels map[string][]label
	// first has the labels of the first span of each resource and
	// connector key; perResource counts the keys of each resource.
	first       map[string][]label
	perResource map[string]int
	dims        []string
	rows        []Series
	timeSeries  int
	truncated   bool
}

func newTable(metric string, order []string) *table {
	return &table{
		metric: metric, order: order, series: map[string]*Series{}, labels: map[string][]label{},
		first: map[string][]label{}, perResource: map[string]int{},
	}
}

// overflow is the label set of the overflow series.
var overflow = []label{{name: DimOverflow, value: "true"}}

// labelKey joins labels into a map key; withAttrOnly also joins the
// attribute-only labels.
func labelKey(ls []label, withAttrOnly bool) string {
	var b strings.Builder
	for _, l := range ls {
		if withAttrOnly || !l.attrOnly {
			b.WriteString(l.name + ":" + l.value + "\x00")
		}
	}
	return b.String()
}

// resolve gives the labels that a span gets in a resource, as the
// connector does: the labels of the first span with the same key, or
// the overflow series when the resource has the most keys already.
func (t *table) resolve(ls []label, rk string, limit int) []label {
	k := rk + "\x03" + labelKey(ls, false)
	if got, ok := t.first[k]; ok {
		return got
	}
	if limit > 0 && t.perResource[rk] >= limit {
		return overflow
	}
	t.first[k] = ls
	t.perResource[rk]++
	return ls
}

// add counts one span (or event) with its labels and value.
func (t *table) add(ls []label, sp *Span, value float64, m *matcher) {
	rk := resourceKey(sp.Resource, m.st.ResourceMetricsKeyAttributes)
	ls = t.resolve(ls, rk, m.st.AggregationCardinalityLimit)
	k := labelKey(ls, true)
	sr := t.series[k]
	if sr == nil {
		sr = &Series{resources: map[string]bool{}, Overflow: len(ls) == 1 && ls[0].name == DimOverflow}
		t.series[k], t.labels[k] = sr, ls
	}
	n, _ := adjustedCount(sp.TraceState)
	calls := int64(n) //nolint:gosec // an adjusted count is at most 2^56
	sr.Calls += calls
	if statusCode(sp.Status) == statusError {
		sr.Errors += calls
	}
	sr.durations = append(sr.durations, value)
	sr.weights = append(sr.weights, n)
	sr.resources[rk] = true
	if m.st.Exemplars.Enabled && sp.TraceID != "" && len(sr.Exemplars) < *m.st.Exemplars.MaxPerDataPoint {
		sr.Exemplars = append(sr.Exemplars, Exemplar{TraceID: sp.TraceID, SpanID: sp.SpanID, Value: value})
	}
}

// columns are the named dimensions in config order, then the other
// (glob) dimensions by name.
func (t *table) columns() []string {
	seen := map[string]bool{}
	var extra []string
	for _, ls := range t.labels {
		for _, l := range ls {
			if !seen[l.name] {
				seen[l.name] = true
				if !slices.Contains(t.order, l.name) {
					extra = append(extra, l.name)
				}
			}
		}
	}
	slices.Sort(extra)
	out := make([]string, 0, len(t.order)+len(extra))
	for _, n := range t.order {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return append(out, extra...)
}

// finish sets the values, the counts and the histograms, sorts the
// series and keeps the first limit rows.
func (t *table) finish(st *Settings, bounds []float64, limit int, hist bool) *Table {
	t.dims = t.columns()
	all := make([]Series, 0, len(t.series))
	for k, sr := range t.series {
		vals := make([]*string, len(t.dims))
		for _, l := range t.labels[k] {
			vals[slices.Index(t.dims, l.name)] = ptr(l.value)
		}
		sr.Values = vals
		sr.Resources = len(sr.resources)
		t.timeSeries += sr.Resources
		sr.ErrorRate = float64(sr.Errors) / float64(sr.Calls)
		if hist {
			histogram(sr, st, bounds)
		}
		sr.durations, sr.weights, sr.resources = nil, nil, nil
		all = append(all, *sr)
	}
	slices.SortFunc(all, func(a, b Series) int {
		return cmp.Or(compareBool(a.Overflow, b.Overflow), cmp.Compare(b.Calls, a.Calls),
			cmp.Compare(key(a.Values), key(b.Values)))
	})
	if len(all) > limit {
		all, t.truncated = all[:limit], true
	}
	t.rows = all
	return &Table{
		Metric: t.metric, Dimensions: t.dims, SeriesCount: len(t.series), TimeSeries: t.timeSeries,
		Series: all, Truncated: t.truncated,
	}
}

// histogram makes the histogram and the percentiles of a series.
func histogram(sr *Series, st *Settings, bounds []float64) {
	for i, d := range sr.durations {
		sr.Sum += d * float64(sr.weights[i])
	}
	var q func(float64) float64
	if bounds != nil {
		sr.BucketCounts = explicitCounts(sr.durations, sr.weights, bounds)
		q = func(p float64) float64 { return explicitQuantile(bounds, sr.BucketCounts, p) }
	} else {
		sr.Exponential = newExpHistogram(sr.durations, sr.weights, cmp.Or(st.Histogram.MaxSize, DefaultMaxSize))
		q = sr.Exponential.quantile
	}
	sr.P50, sr.P95, sr.P99 = q(0.5), q(0.95), q(0.99)
}

// distinct counts the distinct values of each dimension.
func (t *table) distinct() []int {
	out := make([]int, len(t.dims))
	for i := range t.dims {
		vals := map[string]bool{}
		for _, ls := range t.labels {
			for _, l := range ls {
				if l.name == t.dims[i] {
					vals[l.value] = true
				}
			}
		}
		out[i] = len(vals)
	}
	return out
}

// valueFunc gives the histogram value of a span in the unit, or false
// when the span has none.
type valueFunc func(sp *Span, unitMs float64) (float64, bool)

func durationOf(sp *Span, unitMs float64) (float64, bool) { return sp.DurationMs / unitMs, true }

// table puts the spans into series by the default, the base and the
// extra dimensions.
func (m *matcher) table(spans []*Span, extra dimList, metric string, value valueFunc, _ bool) *table {
	t := newTable(metric, m.order(extra))
	for _, sp := range spans {
		v, ok := value(sp, m.st.unitMs())
		if !ok {
			continue
		}
		t.add(m.labels(sp, extra, nil), sp, v, m)
	}
	return t
}

// eventTable counts the span events.
func (m *matcher) eventTable(spans []*Span, metric string) *table {
	t := newTable(metric, m.order(m.events))
	for _, sp := range spans {
		for i := range sp.Events {
			t.add(m.labels(sp, m.events, &sp.Events[i]), sp, sp.DurationMs/m.st.unitMs(), m)
		}
	}
	return t
}

// compareBool puts false before true.
func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

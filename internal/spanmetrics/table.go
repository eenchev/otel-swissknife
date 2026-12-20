package spanmetrics

import (
	"cmp"
	"slices"
	"strings"
)

// label is one dimension of a data point.
type label struct{ name, value string }

// table collects the series of one metric.
type table struct {
	metric     string
	order      []string // the named dimensions, in config order
	series     map[string]*Series
	labels     map[string][]label
	dims       []string
	rows       []Series
	timeSeries int
	truncated  bool
}

func newTable(metric string, order []string) *table {
	return &table{metric: metric, order: order, series: map[string]*Series{}, labels: map[string][]label{}}
}

// add counts one span (or event) with its labels and value.
func (t *table) add(ls []label, sp *Span, value float64, m *matcher) {
	var b strings.Builder
	for _, l := range ls {
		b.WriteString(l.name + ":" + l.value + "\x00")
	}
	k := b.String()
	sr := t.series[k]
	if sr == nil {
		sr = &Series{resources: map[string]bool{}}
		t.series[k], t.labels[k] = sr, ls
	}
	sr.Calls++
	if statusCode(sp.Status) == statusError {
		sr.Errors++
	}
	sr.durations = append(sr.durations, value)
	sr.resources[resourceKey(sp.Resource, m.st.ResourceMetricsKeyAttributes)] = true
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
		sr.durations, sr.resources = nil, nil
		all = append(all, *sr)
	}
	slices.SortFunc(all, func(a, b Series) int {
		return cmp.Or(cmp.Compare(b.Calls, a.Calls), cmp.Compare(key(a.Values), key(b.Values)))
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
	for _, d := range sr.durations {
		sr.Sum += d
	}
	var q func(float64) float64
	if bounds != nil {
		sr.BucketCounts = explicitCounts(sr.durations, bounds)
		q = func(p float64) float64 { return explicitQuantile(bounds, sr.BucketCounts, p) }
	} else {
		sr.Exponential = newExpHistogram(sr.durations, cmp.Or(st.Histogram.MaxSize, DefaultMaxSize))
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

// Package spanmetrics previews the RED metrics (calls, errors, duration)
// that the OpenTelemetry Collector spanmetrics connector derives from
// spans. It follows the connector's names, dimensions and histograms, and
// gives the equivalent connector YAML.
package spanmetrics

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The default dimensions of the connector.
const (
	DimService = "service.name"
	DimName    = "span.name"
	DimKind    = "span.kind"
	DimStatus  = "status.code"
)

// DefaultDimensions are the dimensions of every series, in order.
var DefaultDimensions = []string{DimService, DimName, DimKind, DimStatus}

const (
	// DefaultNamespace is the connector's metric name prefix.
	DefaultNamespace = "traces.span.metrics"
	// DefaultMaxSize is the bucket count of an exponential histogram.
	DefaultMaxSize = 160
	// DefaultLimit is the number of series rows in a result.
	DefaultLimit = 200
	// MaxLimit caps the series rows in a result.
	MaxLimit = 5000
	// WarnSeries is the series count above which the result warns.
	WarnSeries = 1000
	// warnValues is the distinct values of one dimension above which the
	// result warns.
	warnValues  = 100
	statusError = "STATUS_CODE_ERROR"
)

// Histogram types and units.
const (
	Explicit    = "explicit"
	Exponential = "exponential"
	UnitMs      = "ms"
	UnitS       = "s"
)

// DefaultBucketsMs are the connector's explicit buckets, in milliseconds.
var DefaultBucketsMs = []float64{2, 4, 6, 8, 10, 50, 100, 200, 400, 800, 1000, 1400, 2000, 5000, 10000, 15000}

// Dimension is an extra dimension: a span or resource attribute.
type Dimension struct {
	Name string `json:"name"`
	// Default is the value when neither the span nor the resource has the
	// attribute. Without it, the series has no such dimension.
	Default *string `json:"default,omitempty"`
}

// Histogram sets the duration histogram.
type Histogram struct {
	// Type is explicit (the default) or exponential.
	Type string `json:"type,omitempty"`
	// Unit is ms (the default) or s.
	Unit string `json:"unit,omitempty"`
	// Buckets are the explicit bucket bounds in the unit; empty is the
	// connector's default buckets.
	Buckets []float64 `json:"buckets,omitempty"`
	// MaxSize is the exponential bucket count (default 160).
	MaxSize int `json:"max_size,omitempty"`
}

// Settings are the connector settings that change the metrics.
type Settings struct {
	// Namespace is the metric name prefix (default traces.span.metrics).
	Namespace  string      `json:"namespace,omitempty"`
	Dimensions []Dimension `json:"dimensions,omitempty"`
	// ExcludeDimensions removes default dimensions.
	ExcludeDimensions []string  `json:"exclude_dimensions,omitempty"`
	Histogram         Histogram `json:"histogram"`
	// ResourceMetricsKeyAttributes are the resource attributes that make
	// the resource key; empty is all of them.
	ResourceMetricsKeyAttributes []string `json:"resource_metrics_key_attributes,omitempty"`
}

// Span is one span with its resource attributes.
type Span struct {
	Name string
	// Kind is internal, server, client, producer, consumer or unspecified.
	Kind string
	// Status is UNSET, OK or ERROR.
	Status     string
	DurationMs float64
	Attrs      map[string]any
	Resource   map[string]any
}

// Series is one set of dimension values.
type Series struct {
	// Values are in the order of Result.Dimensions; null is a dimension
	// that the series does not have.
	Values []*string `json:"values"`
	// Resources is the number of resource keys: the connector makes one
	// time series per resource key for each metric.
	Resources int     `json:"resources"`
	Calls     int64   `json:"calls"`
	Errors    int64   `json:"errors"`
	ErrorRate float64 `json:"error_rate"`
	// Sum is the sum of the durations, in the unit.
	Sum float64 `json:"sum"`
	P50 float64 `json:"p50"`
	P95 float64 `json:"p95"`
	P99 float64 `json:"p99"`
	// BucketCounts are the explicit histogram counts, one more than the
	// bounds (the last is the overflow).
	BucketCounts []uint64 `json:"bucket_counts,omitempty"`
	// Exponential is the exponential histogram.
	Exponential *ExpHistogram `json:"exponential,omitempty"`

	durations []float64
	resources map[string]bool
}

// Result is the preview.
type Result struct {
	CallsMetric    string `json:"calls_metric"`
	DurationMetric string `json:"duration_metric"`
	// Unit is the duration unit, ms or s.
	Unit string `json:"unit"`
	// HistogramType is explicit or exponential.
	HistogramType string `json:"histogram_type"`
	// Dimensions are the dimension names, in the order of Series.Values.
	Dimensions []string `json:"dimensions"`
	// Bounds are the explicit bucket bounds, in the unit.
	Bounds []float64 `json:"bounds,omitempty"`
	Spans  int       `json:"spans"`
	Calls  int64     `json:"calls"`
	Errors int64     `json:"errors"`
	// SeriesCount is the number of dimension sets.
	SeriesCount int `json:"series_count"`
	// TimeSeries is the number of time series of each metric: the
	// dimension sets times their resource keys.
	TimeSeries int `json:"time_series"`
	// Series are the rows, most calls first, at most the limit.
	Series    []Series `json:"series"`
	Truncated bool     `json:"truncated,omitempty"`
	Warnings  []string `json:"warnings,omitempty"`
	// YAML is the connector config for these settings.
	YAML string `json:"yaml"`
}

// normalize fills the defaults and checks the settings.
func (s *Settings) normalize() error {
	if s.Namespace == "" {
		s.Namespace = DefaultNamespace
	}
	h := &s.Histogram
	h.Type = cmp.Or(h.Type, Explicit)
	h.Unit = cmp.Or(h.Unit, UnitMs)
	if h.Type != Explicit && h.Type != Exponential {
		return fmt.Errorf("histogram type must be %s or %s", Explicit, Exponential)
	}
	if h.Unit != UnitMs && h.Unit != UnitS {
		return fmt.Errorf("histogram unit must be %s or %s", UnitMs, UnitS)
	}
	if h.MaxSize < 0 {
		return errors.New("histogram max_size must be positive")
	}
	for i, b := range h.Buckets {
		if b <= 0 || (i > 0 && b <= h.Buckets[i-1]) {
			return errors.New("histogram buckets must be positive and increasing")
		}
	}
	return s.checkDimensions()
}

// checkDimensions checks the excluded and the extra dimensions.
func (s *Settings) checkDimensions() error {
	for _, d := range s.ExcludeDimensions {
		if !slices.Contains(DefaultDimensions, d) {
			return fmt.Errorf("exclude_dimensions: %q is not a default dimension", d)
		}
	}
	seen := map[string]bool{}
	for _, d := range s.dimensionNames() {
		if d == "" {
			return errors.New("a dimension has no name")
		}
		if seen[d] {
			return fmt.Errorf("dimension %q is two times in the list", d)
		}
		seen[d] = true
	}
	return nil
}

// dimensionNames are the default dimensions that are not excluded, then
// the extra dimensions.
func (s *Settings) dimensionNames() []string {
	var out []string
	for _, d := range DefaultDimensions {
		if !slices.Contains(s.ExcludeDimensions, d) {
			out = append(out, d)
		}
	}
	for _, d := range s.Dimensions {
		out = append(out, d.Name)
	}
	return out
}

// bounds are the explicit bucket bounds in the unit.
func (s *Settings) bounds() []float64 {
	if len(s.Histogram.Buckets) > 0 {
		return s.Histogram.Buckets
	}
	out := make([]float64, len(DefaultBucketsMs))
	for i, b := range DefaultBucketsMs {
		out[i] = b / s.unitMs()
	}
	return out
}

// unitMs is the length of one unit in milliseconds.
func (s *Settings) unitMs() float64 {
	if s.Histogram.Unit == UnitS {
		return 1000
	}
	return 1
}

// Compute derives the metrics of the spans. limit caps the rows (0 is
// DefaultLimit).
func Compute(spans []Span, st Settings, limit int) (*Result, error) {
	if err := st.normalize(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = DefaultLimit
	}
	limit = min(limit, MaxLimit)
	res := &Result{
		CallsMetric:    st.Namespace + ".calls",
		DurationMetric: st.Namespace + ".duration",
		Unit:           st.Histogram.Unit,
		HistogramType:  st.Histogram.Type,
		Dimensions:     st.dimensionNames(),
		Spans:          len(spans),
	}
	if st.Histogram.Type == Explicit {
		res.Bounds = st.bounds()
	}
	series := group(spans, &st)
	for _, sr := range series {
		finish(sr, &st, res.Bounds)
		res.Calls += sr.Calls
		res.Errors += sr.Errors
		res.TimeSeries += sr.Resources
	}
	all := make([]Series, 0, len(series))
	for _, sr := range series {
		all = append(all, *sr)
	}
	slices.SortFunc(all, func(a, b Series) int {
		return cmp.Or(cmp.Compare(b.Calls, a.Calls), cmp.Compare(key(a.Values), key(b.Values)))
	})
	res.SeriesCount = len(all)
	if len(all) > limit {
		all, res.Truncated = all[:limit], true
	}
	res.Series = all
	res.Warnings = warnings(res, distinct(series, len(res.Dimensions)))
	yml, err := YAML(st)
	if err != nil {
		return nil, err
	}
	res.YAML = yml
	return res, nil
}

// group puts the spans into series by their dimension values.
func group(spans []Span, st *Settings) map[string]*Series {
	names := st.dimensionNames()
	out := map[string]*Series{}
	for i := range spans {
		sp := &spans[i]
		vals := make([]*string, len(names))
		for j, n := range names {
			vals[j] = dimensionValue(sp, n, st)
		}
		k := key(vals)
		sr := out[k]
		if sr == nil {
			sr = &Series{Values: vals, resources: map[string]bool{}}
			out[k] = sr
		}
		sr.Calls++
		if statusCode(sp.Status) == statusError {
			sr.Errors++
		}
		sr.durations = append(sr.durations, sp.DurationMs/st.unitMs())
		sr.resources[resourceKey(sp.Resource, st.ResourceMetricsKeyAttributes)] = true
	}
	return out
}

// finish makes the histogram and the percentiles of a series.
func finish(sr *Series, st *Settings, bounds []float64) {
	sr.Resources = len(sr.resources)
	sr.ErrorRate = float64(sr.Errors) / float64(sr.Calls)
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
	sr.durations, sr.resources = nil, nil
}

// dimensionValue is the value of one dimension of a span, or nil.
func dimensionValue(sp *Span, name string, st *Settings) *string {
	switch name {
	case DimService:
		if v, ok := sp.Resource[DimService]; ok {
			return ptr(str(v))
		}
		return ptr("")
	case DimName:
		return ptr(sp.Name)
	case DimKind:
		return ptr(spanKind(sp.Kind))
	case DimStatus:
		return ptr(statusCode(sp.Status))
	}
	if v, ok := sp.Attrs[name]; ok {
		return ptr(str(v))
	}
	if v, ok := sp.Resource[name]; ok {
		return ptr(str(v))
	}
	for _, d := range st.Dimensions {
		if d.Name == name {
			return d.Default
		}
	}
	return nil
}

// spanKind is the connector's span.kind value, such as SPAN_KIND_SERVER.
func spanKind(k string) string {
	return "SPAN_KIND_" + strings.ToUpper(cmp.Or(k, "unspecified"))
}

// statusCode is the connector's status.code value, such as STATUS_CODE_OK.
func statusCode(s string) string {
	return "STATUS_CODE_" + strings.ToUpper(cmp.Or(s, "unset"))
}

func ptr(s string) *string { return &s }

// str renders an attribute value as the connector does.
func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case int64:
		return strconv.FormatInt(x, 10)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

// key is a map key for dimension values; a missing value differs from
// an empty one.
func key(vals []*string) string {
	var b strings.Builder
	for _, v := range vals {
		if v == nil {
			b.WriteString("\x00")
		} else {
			b.WriteString("\x01" + *v)
		}
		b.WriteString("\x02")
	}
	return b.String()
}

// resourceKey identifies a resource by the key attributes (all when
// keys is empty).
func resourceKey(res map[string]any, keys []string) string {
	if len(keys) == 0 {
		for k := range res {
			keys = append(keys, k)
		}
		slices.Sort(keys)
	}
	vals := make([]*string, len(keys))
	for i, k := range keys {
		if v, ok := res[k]; ok {
			vals[i] = ptr(k + "=" + str(v))
		}
	}
	return key(vals)
}

// distinct counts the distinct values of each dimension.
func distinct(series map[string]*Series, n int) []int {
	sets := make([]map[string]bool, n)
	for i := range sets {
		sets[i] = map[string]bool{}
	}
	for _, sr := range series {
		for i, v := range sr.Values {
			if v != nil {
				sets[i][*v] = true
			}
		}
	}
	out := make([]int, n)
	for i, s := range sets {
		out[i] = len(s)
	}
	return out
}

// warnings tell about a high cardinality.
func warnings(res *Result, distinct []int) []string {
	var out []string
	if res.TimeSeries > WarnSeries {
		out = append(out, fmt.Sprintf(
			"%d time series for each metric: a high cardinality makes the metrics backend slow and expensive",
			res.TimeSeries))
	}
	for i, n := range distinct {
		switch {
		case n <= warnValues:
		case res.Dimensions[i] == DimName:
			out = append(out, fmt.Sprintf("%d distinct span names: check that the span names do not contain IDs", n))
		default:
			out = append(out, fmt.Sprintf(
				"dimension %s has %d distinct values: use a dimension with fewer values", res.Dimensions[i], n))
		}
	}
	return out
}

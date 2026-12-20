// Package spanmetrics previews the metrics that the OpenTelemetry
// Collector spanmetrics connector (v0.167) derives from spans: calls,
// duration, self time and events, with the connector's names,
// dimensions, histograms and exemplars. It also gives the equivalent
// connector YAML. The parity test in the parity directory compares it
// with the real connector.
package spanmetrics

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The default dimensions of the connector.
const (
	DimService  = "service.name"
	DimName     = "span.name"
	DimKind     = "span.kind"
	DimStatus   = "status.code"
	DimInstance = "collector.instance.id"
)

// The optional dimensions of the connector.
const (
	DimScopeName      = "span.instrumentation.scope.name"
	DimScopeVersion   = "span.instrumentation.scope.version"
	DimSamplingMethod = "sampling.method"
	// DimOverflow is the only dimension of the overflow series.
	DimOverflow = "otel.metric.overflow"
)

// DefaultDimensions are the dimensions of every series, in order.
var DefaultDimensions = []string{DimService, DimName, DimKind, DimStatus, DimInstance}

// InstanceID is the value of collector.instance.id in the preview. Each
// Collector has its own random ID; it does not change the series count
// of one Collector.
const InstanceID = "<instance id>"

const (
	// DefaultNamespace is the connector's metric name prefix.
	DefaultNamespace = "traces.span.metrics"
	// DefaultMaxSize is the bucket count of an exponential histogram.
	DefaultMaxSize = 160
	// DefaultExemplars is the connector's max_per_data_point.
	DefaultExemplars = 5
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

// Dimension is an extra dimension: a span, event or resource attribute
// by name, or all attributes whose key matches a glob ('.' separates).
type Dimension struct {
	Name string `json:"name,omitempty"`
	// Default is the value when no attribute has the name. Without it,
	// the series has no such dimension. Not with Glob.
	Default *string `json:"default,omitempty"`
	// Glob matches attribute keys: * in one part, ** over parts.
	Glob string `json:"glob,omitempty"`
}

// Histogram sets the duration histogram.
type Histogram struct {
	// Disable turns off the duration (and self-time) metric.
	Disable bool `json:"disable,omitempty"`
	// Type is explicit (the default) or exponential.
	Type string `json:"type,omitempty"`
	// Unit is ms (the default) or s.
	Unit string `json:"unit,omitempty"`
	// Buckets are the explicit bucket bounds in the unit; empty is the
	// connector's default buckets.
	Buckets []float64 `json:"buckets,omitempty"`
	// MaxSize is the exponential bucket count (default 160).
	MaxSize int `json:"max_size,omitempty"`
	// Dimensions are added only to the duration and self-time metrics.
	Dimensions []Dimension `json:"dimensions,omitempty"`
	// SelfTime adds the duration_self_time metric: the time of a span
	// without the time of its children.
	SelfTime bool `json:"self_time,omitempty"`
}

// Events sets the events metric: a count of span events.
type Events struct {
	Enabled bool `json:"enabled,omitempty"`
	// Dimensions are added to the events metric, for example
	// exception.type. The event attributes come before the resource.
	Dimensions []Dimension `json:"dimensions,omitempty"`
}

// Exemplars sets the exemplars of each data point.
type Exemplars struct {
	Enabled bool `json:"enabled,omitempty"`
	// MaxPerDataPoint is the number of exemplars (default 5).
	MaxPerDataPoint *int `json:"max_per_data_point,omitempty"`
}

// Settings are the connector settings that change the metrics.
type Settings struct {
	// Namespace is the metric name prefix (default traces.span.metrics).
	Namespace  string      `json:"namespace,omitempty"`
	Dimensions []Dimension `json:"dimensions,omitempty"`
	// CallsDimensions are added only to the calls metric.
	CallsDimensions []Dimension `json:"calls_dimensions,omitempty"`
	// ExcludeDimensions removes default dimensions.
	ExcludeDimensions []string  `json:"exclude_dimensions,omitempty"`
	Histogram         Histogram `json:"histogram"`
	Events            Events    `json:"events"`
	Exemplars         Exemplars `json:"exemplars"`
	// ResourceMetricsKeyAttributes are the resource attributes that make
	// the resource key; empty is all of them.
	ResourceMetricsKeyAttributes []string `json:"resource_metrics_key_attributes,omitempty"`
	// IncludeInstrumentationScope are the scope names whose name and
	// version become dimensions. As in the connector, the scope is not
	// part of the series key: a series keeps the scope of its first span.
	IncludeInstrumentationScope []string `json:"include_instrumentation_scope,omitempty"`
	// AggregationCardinalityLimit is the most series per metric and
	// resource key; 0 is no limit. Spans of new series over the limit go
	// to one series with only otel.metric.overflow=true.
	AggregationCardinalityLimit int `json:"aggregation_cardinality_limit,omitempty"`
	// AddResourceAttributes copies the resource attributes to the
	// metrics. With the default feature gates of v0.167 the connector does
	// this already, so the series do not change.
	AddResourceAttributes bool `json:"add_resource_attributes,omitempty"`
	// EnableMetricsSamplingMethod adds sampling.method: extrapolated for
	// a span with a sampling threshold (ot=th) in its trace state, else
	// counted.
	EnableMetricsSamplingMethod bool `json:"enable_metrics_sampling_method,omitempty"`
}

// Event is a span event.
type Event struct {
	Name  string
	Attrs map[string]any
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
	// TraceID, SpanID and ParentID are hex; Start and End are Unix
	// nanoseconds. Self time and exemplars use them.
	TraceID, SpanID, ParentID string
	Start, End                int64
	Events                    []Event
	// ScopeName and ScopeVersion are the instrumentation scope.
	ScopeName, ScopeVersion string
	// TraceState is the W3C trace state. A sampling threshold (ot=th)
	// makes the span count as more than 1.
	TraceState string
}

// Exemplar is a span that a data point links to.
type Exemplar struct {
	TraceID string  `json:"trace_id"`
	SpanID  string  `json:"span_id"`
	Value   float64 `json:"value"`
}

// Series is one set of dimension values.
type Series struct {
	// Values are in the order of the dimensions of the table; null is a
	// dimension that the series does not have.
	Values []*string `json:"values"`
	// Resources is the number of resource keys: the connector makes one
	// time series per resource key for each metric.
	Resources int `json:"resources"`
	// Calls is the count of spans (events in the events table).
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
	Exemplars   []Exemplar    `json:"exemplars,omitempty"`
	// Overflow is the series otel.metric.overflow=true: the spans of new
	// series after the cardinality limit. It is always the last row.
	Overflow bool `json:"overflow,omitempty"`

	durations []float64
	weights   []uint64 // the adjusted count of each duration
	resources map[string]bool
}

// Table is the series of one metric.
type Table struct {
	Metric string `json:"metric"`
	// Dimensions are the dimension names, in the order of Series.Values.
	Dimensions []string `json:"dimensions"`
	// SeriesCount is the number of dimension sets.
	SeriesCount int `json:"series_count"`
	// TimeSeries is the dimension sets times their resource keys.
	TimeSeries int      `json:"time_series"`
	Series     []Series `json:"series"`
	Truncated  bool     `json:"truncated,omitempty"`
}

// Result is the preview. Its top-level series are those of the calls
// metric; they also have the duration when the duration metric has the
// same dimensions. Duration, SelfTime and Events are the other tables.
type Result struct {
	CallsMetric    string `json:"calls_metric"`
	DurationMetric string `json:"duration_metric,omitempty"`
	// Unit is the duration unit, ms or s.
	Unit string `json:"unit"`
	// HistogramType is explicit or exponential.
	HistogramType string `json:"histogram_type"`
	// Dimensions are the dimension names, in the order of Series.Values.
	Dimensions []string `json:"dimensions"`
	// Bounds are the explicit bucket bounds, in the unit.
	Bounds []float64 `json:"bounds,omitempty"`
	Spans  int       `json:"spans"`
	// Skipped are the spans without service.name: the connector drops them.
	Skipped int   `json:"skipped,omitempty"`
	Calls   int64 `json:"calls"`
	Errors  int64 `json:"errors"`
	// SeriesCount is the number of dimension sets of the calls metric.
	SeriesCount int `json:"series_count"`
	// TimeSeries is the number of time series of the calls metric.
	TimeSeries int `json:"time_series"`
	// Series are the rows, most calls first, at most the limit.
	Series    []Series `json:"series"`
	Truncated bool     `json:"truncated,omitempty"`
	// Duration is set when the duration metric has other dimensions than
	// the calls metric (calls_dimensions or histogram.dimensions).
	Duration *Table   `json:"duration,omitempty"`
	SelfTime *Table   `json:"self_time,omitempty"`
	Events   *Table   `json:"events,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
	// YAML is the connector config for these settings.
	YAML string `json:"yaml"`
}

// Compute derives the metrics of the spans. limit caps the rows (0 is
// DefaultLimit).
func Compute(spans []Span, st Settings, limit int) (*Result, error) {
	m, err := st.compile()
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = DefaultLimit
	}
	limit = min(limit, MaxLimit)
	res := &Result{
		CallsMetric: st.Namespace + ".calls", Unit: st.Histogram.Unit,
		HistogramType: st.Histogram.Type, Spans: len(spans),
	}
	if st.Histogram.Type == Explicit {
		res.Bounds = st.bounds()
	}
	kept := make([]*Span, 0, len(spans))
	for i := range spans {
		if _, ok := spans[i].Resource[DimService]; ok {
			kept = append(kept, &spans[i])
		} else {
			res.Skipped++
		}
	}
	shared := !st.Histogram.Disable && m.calls.empty() && m.duration.empty()
	calls := m.table(kept, m.calls, st.Namespace+".calls", durationOf, shared)
	calls.finish(&st, res.Bounds, limit, shared)
	res.Dimensions, res.Series, res.SeriesCount = calls.dims, calls.rows, len(calls.series)
	res.TimeSeries, res.Truncated = calls.timeSeries, calls.truncated
	for _, sr := range calls.series {
		res.Calls += sr.Calls
		res.Errors += sr.Errors
	}
	tables := []*table{calls}
	if !st.Histogram.Disable {
		res.DurationMetric = st.Namespace + ".duration"
		if !shared {
			t := m.table(kept, m.duration, res.DurationMetric, durationOf, true)
			res.Duration = t.finish(&st, res.Bounds, limit, true)
			tables = append(tables, t)
		}
		if st.Histogram.SelfTime {
			t := m.table(kept, m.duration, st.Namespace+".duration_self_time", selfTimes(kept), true)
			res.SelfTime = t.finish(&st, res.Bounds, limit, true)
			tables = append(tables, t)
		}
	}
	if st.Events.Enabled {
		t := m.eventTable(kept, st.Namespace+".events")
		res.Events = t.finish(&st, nil, limit, false)
		tables = append(tables, t)
	}
	res.Warnings = warnings(res, tables)
	if res.YAML, err = YAML(st); err != nil {
		return nil, err
	}
	return res, nil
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

// warnings tell about a high cardinality and dropped spans.
func warnings(res *Result, tables []*table) []string {
	var out []string
	if res.Skipped > 0 {
		out = append(out, fmt.Sprintf("%d spans have no service.name: the connector drops them", res.Skipped))
	}
	for _, t := range tables {
		if t.timeSeries > WarnSeries {
			out = append(out, fmt.Sprintf(
				"%s has %d time series: a high cardinality makes the metrics backend slow and expensive",
				t.metric, t.timeSeries))
		}
	}
	for _, t := range tables {
		for _, sr := range t.series {
			if sr.Overflow {
				out = append(out, fmt.Sprintf(
					"%s: %d spans or events are in the overflow series (otel.metric.overflow=true): the cardinality limit is reached",
					t.metric, sr.Calls))
			}
		}
	}
	calls := tables[0]
	for i, n := range calls.distinct() {
		switch {
		case n <= warnValues:
		case calls.dims[i] == DimName:
			out = append(out, fmt.Sprintf("%d distinct span names: check that the span names do not contain IDs", n))
		default:
			out = append(out, fmt.Sprintf(
				"dimension %s has %d distinct values: use a dimension with fewer values", calls.dims[i], n))
		}
	}
	return out
}

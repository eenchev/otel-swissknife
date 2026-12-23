package model

import (
	"encoding/hex"
	"slices"
	"strings"
	"time"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	colprofilespb "go.opentelemetry.io/proto/otlp/collector/profiles/v1development"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	profilespb "go.opentelemetry.io/proto/otlp/profiles/v1development"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/numutil"
)

// View is a flat, read-only look at one OTLP item: a span, one metric data
// point, one log record or one profile, together with its resource and
// scope.
type View struct {
	Signal   Signal
	Resource *resourcepb.Resource
	Scope    *commonpb.InstrumentationScope
	// Name is what the name filter matches: span name, metric name, the
	// log body (event name when the body is empty), or the profile's
	// sample type and unit (cpu/nanoseconds).
	Name string
	// Type is the span kind, metric type, log severity class or profile
	// sample type.
	Type string
	// Error is true for spans with status ERROR and logs with severity >= ERROR.
	Error bool
	// Attrs are the item's own attributes (span / data point / log record).
	Attrs []*commonpb.KeyValue

	span   *tracepb.Span
	metric *metricspb.Metric
	dp     any
	log    *logspb.LogRecord
	// profile and the dictionary of its request.
	profile *profilespb.Profile
	dict    *profilespb.ProfilesDictionary
	// raw has the encoding of the item at index (nil: none).
	raw   *Raw
	index int
	// service is the service of the resource, when hasService (see Scan).
	service    string
	hasService bool
}

// Service returns the service of the resource (see ServiceOf): by default
// its service.name, or "" if missing.
func (v *View) Service() string {
	if v.hasService {
		return v.service
	}
	return ServiceOf(v.Resource.GetAttributes())
}

// Label is the short name used in "top names" statistics.
func (v *View) Label() string {
	if v.Signal == Logs {
		return v.Type
	}
	return v.Name
}

// WalkTraces calls fn for every span of the request.
func WalkTraces(req *coltracepb.ExportTraceServiceRequest, fn func(*View)) {
	walkTraces(req, newView, fn)
}

func walkTraces(req *coltracepb.ExportTraceServiceRequest, mk func(View) *View, fn func(*View)) {
	for _, rs := range req.GetResourceSpans() {
		for _, ss := range rs.GetScopeSpans() {
			for _, sp := range ss.GetSpans() {
				fn(mk(View{
					Signal:   Traces,
					Resource: rs.GetResource(),
					Scope:    ss.GetScope(),
					Name:     sp.GetName(),
					Type:     spanKind(sp.GetKind()),
					Error:    sp.GetStatus().GetCode() == tracepb.Status_STATUS_CODE_ERROR,
					Attrs:    sp.GetAttributes(),
					span:     sp,
				}))
			}
		}
	}
}

// WalkMetrics calls fn for every data point of the request.
func WalkMetrics(req *colmetricspb.ExportMetricsServiceRequest, fn func(*View)) {
	walkMetrics(req, newView, fn)
}

func walkMetrics(req *colmetricspb.ExportMetricsServiceRequest, mk func(View) *View, fn func(*View)) {
	for _, rm := range req.GetResourceMetrics() {
		for _, sm := range rm.GetScopeMetrics() {
			for _, m := range sm.GetMetrics() {
				base := View{
					Signal:   Metrics,
					Resource: rm.GetResource(),
					Scope:    sm.GetScope(),
					Name:     m.GetName(),
					Type:     MetricType(m),
					metric:   m,
				}
				dataPoints(m, func(attrs []*commonpb.KeyValue, dp any) {
					v := base
					v.Attrs = attrs
					v.dp = dp
					fn(mk(v))
				})
			}
		}
	}
}

// dataPoints calls fn for every data point of m.
func dataPoints(m *metricspb.Metric, fn func(attrs []*commonpb.KeyValue, dp any)) {
	switch d := m.GetData().(type) {
	case *metricspb.Metric_Gauge:
		for _, dp := range d.Gauge.GetDataPoints() {
			fn(dp.GetAttributes(), dp)
		}
	case *metricspb.Metric_Sum:
		for _, dp := range d.Sum.GetDataPoints() {
			fn(dp.GetAttributes(), dp)
		}
	case *metricspb.Metric_Histogram:
		for _, dp := range d.Histogram.GetDataPoints() {
			fn(dp.GetAttributes(), dp)
		}
	case *metricspb.Metric_ExponentialHistogram:
		for _, dp := range d.ExponentialHistogram.GetDataPoints() {
			fn(dp.GetAttributes(), dp)
		}
	case *metricspb.Metric_Summary:
		for _, dp := range d.Summary.GetDataPoints() {
			fn(dp.GetAttributes(), dp)
		}
	}
}

// WalkLogs calls fn for every log record of the request.
func WalkLogs(req *collogspb.ExportLogsServiceRequest, fn func(*View)) { walkLogs(req, newView, fn) }

func walkLogs(req *collogspb.ExportLogsServiceRequest, mk func(View) *View, fn func(*View)) {
	for _, rl := range req.GetResourceLogs() {
		for _, sl := range rl.GetScopeLogs() {
			for _, lr := range sl.GetLogRecords() {
				name := AnyToString(lr.GetBody())
				if name == "" {
					name = lr.GetEventName()
				}
				sev := lr.GetSeverityNumber()
				fn(mk(View{
					Signal:   Logs,
					Resource: rl.GetResource(),
					Scope:    sl.GetScope(),
					Name:     name,
					Type:     SeverityClass(sev),
					Error:    sev >= logspb.SeverityNumber_SEVERITY_NUMBER_ERROR,
					Attrs:    lr.GetAttributes(),
					log:      lr,
				}))
			}
		}
	}
}

// CountTraces returns the number of spans.
func CountTraces(req *coltracepb.ExportTraceServiceRequest) (n int) {
	for _, rs := range req.GetResourceSpans() {
		for _, ss := range rs.GetScopeSpans() {
			n += len(ss.GetSpans())
		}
	}
	return n
}

// CountMetrics returns the number of data points.
func CountMetrics(req *colmetricspb.ExportMetricsServiceRequest) (n int) {
	for _, rm := range req.GetResourceMetrics() {
		for _, sm := range rm.GetScopeMetrics() {
			for _, m := range sm.GetMetrics() {
				dataPoints(m, func([]*commonpb.KeyValue, any) { n++ })
			}
		}
	}
	return n
}

// CountLogs returns the number of log records.
func CountLogs(req *collogspb.ExportLogsServiceRequest) (n int) {
	for _, rl := range req.GetResourceLogs() {
		for _, sl := range rl.GetScopeLogs() {
			n += len(sl.GetLogRecords())
		}
	}
	return n
}

func spanKind(k tracepb.Span_SpanKind) string {
	switch k {
	case tracepb.Span_SPAN_KIND_INTERNAL:
		return "internal"
	case tracepb.Span_SPAN_KIND_SERVER:
		return "server"
	case tracepb.Span_SPAN_KIND_CLIENT:
		return "client"
	case tracepb.Span_SPAN_KIND_PRODUCER:
		return "producer"
	case tracepb.Span_SPAN_KIND_CONSUMER:
		return "consumer"
	default:
		return unspecified
	}
}

// MetricType returns the lower-case metric data type.
func MetricType(m *metricspb.Metric) string {
	switch m.GetData().(type) {
	case *metricspb.Metric_Gauge:
		return "gauge"
	case *metricspb.Metric_Sum:
		return "sum"
	case *metricspb.Metric_Histogram:
		return "histogram"
	case *metricspb.Metric_ExponentialHistogram:
		return "exponential_histogram"
	case *metricspb.Metric_Summary:
		return "summary"
	}
	return "empty"
}

// SeverityClass maps a severity number to its range name.
func SeverityClass(s logspb.SeverityNumber) string {
	switch {
	case s >= 21:
		return "fatal"
	case s >= 17:
		return "error"
	case s >= 13:
		return "warn"
	case s >= 9:
		return "info"
	case s >= 5:
		return "debug"
	case s >= 1:
		return "trace"
	}
	return unspecified
}

func ts(nanos uint64) any {
	if nanos == 0 {
		return nil
	}
	return time.Unix(0, numutil.I64(nanos)).UTC().Format(time.RFC3339Nano)
}

func hexID(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return hex.EncodeToString(b)
}

// ScopeMap renders the instrumentation scope.
func (v *View) ScopeMap() map[string]any {
	return map[string]any{
		"name":        v.Scope.GetName(),
		"version":     v.Scope.GetVersion(),
		keyAttributes: AttrsToMap(v.Scope.GetAttributes()),
	}
}

// Item renders the item itself as a JSON-friendly map.
func (v *View) Item() map[string]any {
	switch {
	case v.span != nil:
		return spanMap(v.span)
	case v.metric != nil:
		return dataPointMap(v.metric, v.dp)
	case v.log != nil:
		return logMap(v.log)
	case v.profile != nil:
		return v.profileMap()
	}
	return nil
}

func spanMap(sp *tracepb.Span) map[string]any {
	events := make([]map[string]any, 0, len(sp.GetEvents()))
	for _, e := range sp.GetEvents() {
		events = append(events, map[string]any{
			"name":        e.GetName(),
			keyTime:       ts(e.GetTimeUnixNano()),
			keyAttributes: AttrsToMap(e.GetAttributes()),
		})
	}
	links := make([]map[string]any, 0, len(sp.GetLinks()))
	for _, l := range sp.GetLinks() {
		links = append(links, map[string]any{
			keyTraceID:    hexID(l.GetTraceId()),
			keySpanID:     hexID(l.GetSpanId()),
			keyAttributes: AttrsToMap(l.GetAttributes()),
		})
	}
	var durMs float64
	if sp.GetEndTimeUnixNano() >= sp.GetStartTimeUnixNano() {
		durMs = float64(sp.GetEndTimeUnixNano()-sp.GetStartTimeUnixNano()) / 1e6
	}
	return map[string]any{
		"name":           sp.GetName(),
		"kind":           spanKind(sp.GetKind()),
		keyTraceID:       hexID(sp.GetTraceId()),
		keySpanID:        hexID(sp.GetSpanId()),
		"parent_span_id": hexID(sp.GetParentSpanId()),
		"trace_state":    sp.GetTraceState(),
		"start_time":     ts(sp.GetStartTimeUnixNano()),
		"end_time":       ts(sp.GetEndTimeUnixNano()),
		"duration_ms":    durMs,
		"status": map[string]any{
			"code":    strings.TrimPrefix(sp.GetStatus().GetCode().String(), "STATUS_CODE_"),
			"message": sp.GetStatus().GetMessage(),
		},
		keyAttributes:              AttrsToMap(sp.GetAttributes()),
		"events":                   events,
		"links":                    links,
		"dropped_attributes_count": sp.GetDroppedAttributesCount(),
	}
}

func dataPointMap(m *metricspb.Metric, dp any) map[string]any {
	out := map[string]any{
		"metric":      m.GetName(),
		"description": m.GetDescription(),
		"unit":        m.GetUnit(),
		"type":        MetricType(m),
	}
	switch d := m.GetData().(type) {
	case *metricspb.Metric_Sum:
		out["temporality"] = temporality(d.Sum.GetAggregationTemporality())
		out["monotonic"] = d.Sum.GetIsMonotonic()
	case *metricspb.Metric_Histogram:
		out["temporality"] = temporality(d.Histogram.GetAggregationTemporality())
	case *metricspb.Metric_ExponentialHistogram:
		out["temporality"] = temporality(d.ExponentialHistogram.GetAggregationTemporality())
	}
	switch p := dp.(type) {
	case *metricspb.NumberDataPoint:
		numberPointMap(out, p)
	case *metricspb.HistogramDataPoint:
		histogramPointMap(out, p)
	case *metricspb.ExponentialHistogramDataPoint:
		expHistogramPointMap(out, p)
	case *metricspb.SummaryDataPoint:
		pointCommon(out, p)
		out["count"] = p.GetCount()
		out["sum"] = Float(p.GetSum())
		q := make([]map[string]any, 0, len(p.GetQuantileValues()))
		for _, qv := range p.GetQuantileValues() {
			q = append(q, map[string]any{"quantile": Float(qv.GetQuantile()), "value": Float(qv.GetValue())})
		}
		out["quantiles"] = q
	}
	return out
}

// point is what every data point type has.
type point interface {
	GetAttributes() []*commonpb.KeyValue
	GetTimeUnixNano() uint64
	GetStartTimeUnixNano() uint64
	GetFlags() uint32
}

func pointCommon(out map[string]any, p point) {
	out[keyAttributes] = AttrsToMap(p.GetAttributes())
	out["time"] = ts(p.GetTimeUnixNano())
	out["start_time"] = ts(p.GetStartTimeUnixNano())
	out["flags"] = p.GetFlags()
}

func numberPointMap(out map[string]any, p *metricspb.NumberDataPoint) {
	pointCommon(out, p)
	switch val := p.GetValue().(type) {
	case *metricspb.NumberDataPoint_AsInt:
		out["value"] = val.AsInt
	case *metricspb.NumberDataPoint_AsDouble:
		out["value"] = Float(val.AsDouble)
	}
	out["exemplars"] = exemplarList(p.GetExemplars())
}

// setOpt sets out[k] when the optional field is present.
func setOpt(out map[string]any, k string, v *float64) {
	if v != nil {
		out[k] = Float(*v)
	}
}

func histogramPointMap(out map[string]any, p *metricspb.HistogramDataPoint) {
	pointCommon(out, p)
	out["count"] = p.GetCount()
	setOpt(out, "sum", p.Sum)
	setOpt(out, "min", p.Min)
	setOpt(out, "max", p.Max)
	out["bucket_counts"] = p.GetBucketCounts()
	out["explicit_bounds"] = floats(p.GetExplicitBounds())
	out["exemplars"] = exemplarList(p.GetExemplars())
}

func expHistogramPointMap(out map[string]any, p *metricspb.ExponentialHistogramDataPoint) {
	pointCommon(out, p)
	out["count"] = p.GetCount()
	setOpt(out, "sum", p.Sum)
	setOpt(out, "min", p.Min)
	setOpt(out, "max", p.Max)
	out["scale"] = p.GetScale()
	out["zero_count"] = p.GetZeroCount()
	out["positive"] = buckets(p.GetPositive())
	out["negative"] = buckets(p.GetNegative())
	out["exemplars"] = exemplarList(p.GetExemplars())
}

func temporality(t metricspb.AggregationTemporality) string {
	return strings.ToLower(strings.TrimPrefix(t.String(), "AGGREGATION_TEMPORALITY_"))
}

func logMap(lr *logspb.LogRecord) map[string]any {
	return map[string]any{
		keyTime:           ts(lr.GetTimeUnixNano()),
		"observed_time":   ts(lr.GetObservedTimeUnixNano()),
		"severity_number": int32(lr.GetSeverityNumber()),
		"severity_text":   lr.GetSeverityText(),
		"severity_class":  SeverityClass(lr.GetSeverityNumber()),
		"event_name":      lr.GetEventName(),
		"body":            AnyToGo(lr.GetBody()),
		keyAttributes:     AttrsToMap(lr.GetAttributes()),
		keyTraceID:        hexID(lr.GetTraceId()),
		keySpanID:         hexID(lr.GetSpanId()),
		"flags":           lr.GetFlags(),
	}
}

// Span returns the span of a traces view (nil otherwise).
func (v *View) Span() *tracepb.Span { return v.span }

// Timestamp is when the item happened, in Unix nanoseconds: the span end,
// the data point time, or the log time (the observed time when the log
// has none). 0 means unknown.
func (v *View) Timestamp() uint64 {
	switch {
	case v.span != nil:
		return v.span.GetEndTimeUnixNano()
	case v.log != nil:
		if t := v.log.GetTimeUnixNano(); t != 0 {
			return t
		}
		return v.log.GetObservedTimeUnixNano()
	case v.profile != nil:
		return v.profile.GetTimeUnixNano()
	}
	if p, ok := v.dp.(point); ok {
		return p.GetTimeUnixNano()
	}
	return 0
}

// Point returns the data point of a metrics view (nil otherwise).
func (v *View) Point() proto.Message {
	p, _ := v.dp.(proto.Message)
	return p
}

// Metric returns the metric of a metrics view (nil otherwise).
func (v *View) Metric() *metricspb.Metric { return v.metric }

// Log returns the log record of a logs view (nil otherwise).
func (v *View) Log() *logspb.LogRecord { return v.log }

// Temporality returns the aggregation temporality of a metric, if any.
func (v *View) Temporality() string {
	switch d := v.metric.GetData().(type) {
	case *metricspb.Metric_Sum:
		return temporality(d.Sum.GetAggregationTemporality())
	case *metricspb.Metric_Histogram:
		return temporality(d.Histogram.GetAggregationTemporality())
	case *metricspb.Metric_ExponentialHistogram:
		return temporality(d.ExponentialHistogram.GetAggregationTemporality())
	}
	return ""
}

// NumberValue returns the value of a gauge or sum data point.
func (v *View) NumberValue() (float64, bool) {
	p, ok := v.dp.(*metricspb.NumberDataPoint)
	if !ok {
		return 0, false
	}
	switch val := p.GetValue().(type) {
	case *metricspb.NumberDataPoint_AsInt:
		return float64(val.AsInt), true
	case *metricspb.NumberDataPoint_AsDouble:
		return val.AsDouble, true
	}
	return 0, false
}

const (
	keyTime    = "time"
	keyTraceID = "trace_id"
	keySpanID  = "span_id"
)

func exemplarList(exs []*metricspb.Exemplar) []map[string]any {
	out := make([]map[string]any, 0, len(exs))
	for _, e := range exs {
		m := map[string]any{
			keyTime:       ts(e.GetTimeUnixNano()),
			keyTraceID:    hexID(e.GetTraceId()),
			keySpanID:     hexID(e.GetSpanId()),
			keyAttributes: AttrsToMap(e.GetFilteredAttributes()),
		}
		switch v := e.GetValue().(type) {
		case *metricspb.Exemplar_AsInt:
			m["value"] = v.AsInt
		case *metricspb.Exemplar_AsDouble:
			m["value"] = Float(v.AsDouble)
		}
		out = append(out, m)
	}
	return out
}

// ExemplarTraceIDs returns the distinct hex trace ids of a data point's
// exemplars.
func (v *View) ExemplarTraceIDs() []string {
	p, ok := v.dp.(interface{ GetExemplars() []*metricspb.Exemplar })
	if !ok {
		return nil
	}
	var out []string
	for _, e := range p.GetExemplars() {
		if id := hexID(e.GetTraceId()); id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// TraceID returns the hex trace id of a span or log record.
func (v *View) TraceID() string {
	if v.span != nil {
		return hexID(v.span.GetTraceId())
	}
	return hexID(v.log.GetTraceId())
}

// BuildRequest groups items (all of one signal) back into an OTLP export
// request, keeping their resources and scopes. Data points of one metric
// are put back under a copy of that metric.
func BuildRequest(sig Signal, views []*View) proto.Message {
	switch sig {
	case Traces:
		return buildTraces(views)
	case Metrics:
		return buildMetrics(views)
	case Profiles:
		return buildProfiles(views)
	default:
		return buildLogs(views)
	}
}

// ssKey groups items by resource and scope.
type ssKey struct {
	r *resourcepb.Resource
	s *commonpb.InstrumentationScope
}

// group regroups views by resource and then scope, creating each
// container on first use with newRS and newSS, and adds each view to its
// scope container.
func group[RS, SS any](
	views []*View,
	newRS func(*resourcepb.Resource) RS,
	newSS func(RS, *commonpb.InstrumentationScope) SS,
	add func(SS, *View),
) {
	rs := map[*resourcepb.Resource]RS{}
	ss := map[ssKey]SS{}
	for _, v := range views {
		r, ok := rs[v.Resource]
		if !ok {
			r = newRS(v.Resource)
			rs[v.Resource] = r
		}
		k := ssKey{v.Resource, v.Scope}
		sc, ok := ss[k]
		if !ok {
			sc = newSS(r, v.Scope)
			ss[k] = sc
		}
		add(sc, v)
	}
}

// push appends v to *s and returns v.
func push[T any](s *[]*T, v *T) *T {
	*s = append(*s, v)
	return v
}

//nolint:dupl // buildLogs is the same regrouping over the log types.
func buildTraces(views []*View) proto.Message {
	req := &coltracepb.ExportTraceServiceRequest{}
	group(views,
		func(r *resourcepb.Resource) *tracepb.ResourceSpans {
			return push(&req.ResourceSpans, &tracepb.ResourceSpans{Resource: r})
		},
		func(rs *tracepb.ResourceSpans, sc *commonpb.InstrumentationScope) *tracepb.ScopeSpans {
			return push(&rs.ScopeSpans, &tracepb.ScopeSpans{Scope: sc})
		},
		func(ss *tracepb.ScopeSpans, v *View) { ss.Spans = append(ss.Spans, v.span) })
	return req
}

//nolint:dupl // buildTraces is the same regrouping over the span types.
func buildLogs(views []*View) proto.Message {
	req := &collogspb.ExportLogsServiceRequest{}
	group(views,
		func(r *resourcepb.Resource) *logspb.ResourceLogs {
			return push(&req.ResourceLogs, &logspb.ResourceLogs{Resource: r})
		},
		func(rl *logspb.ResourceLogs, sc *commonpb.InstrumentationScope) *logspb.ScopeLogs {
			return push(&rl.ScopeLogs, &logspb.ScopeLogs{Scope: sc})
		},
		func(sl *logspb.ScopeLogs, v *View) { sl.LogRecords = append(sl.LogRecords, v.log) })
	return req
}

func buildMetrics(views []*View) proto.Message {
	req := &colmetricspb.ExportMetricsServiceRequest{}
	type mKey struct {
		s *metricspb.ScopeMetrics
		m *metricspb.Metric
	}
	ms := map[mKey]*metricspb.Metric{}
	group(views,
		func(r *resourcepb.Resource) *metricspb.ResourceMetrics {
			return push(&req.ResourceMetrics, &metricspb.ResourceMetrics{Resource: r})
		},
		func(rm *metricspb.ResourceMetrics, sc *commonpb.InstrumentationScope) *metricspb.ScopeMetrics {
			return push(&rm.ScopeMetrics, &metricspb.ScopeMetrics{Scope: sc})
		},
		func(sm *metricspb.ScopeMetrics, v *View) {
			m := ms[mKey{sm, v.metric}]
			if m == nil {
				m = emptyMetricLike(v.metric)
				ms[mKey{sm, v.metric}] = m
				sm.Metrics = append(sm.Metrics, m)
			}
			appendDataPoint(m, v.dp)
		})
	return req
}

// emptyMetricLike copies m's identity and data settings, without points.
func emptyMetricLike(src *metricspb.Metric) *metricspb.Metric {
	m := &metricspb.Metric{
		Name: src.GetName(), Description: src.GetDescription(), Unit: src.GetUnit(), Metadata: src.GetMetadata(),
	}
	switch d := src.GetData().(type) {
	case *metricspb.Metric_Gauge:
		m.Data = &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{}}
	case *metricspb.Metric_Sum:
		m.Data = &metricspb.Metric_Sum{Sum: &metricspb.Sum{
			AggregationTemporality: d.Sum.GetAggregationTemporality(), IsMonotonic: d.Sum.GetIsMonotonic(),
		}}
	case *metricspb.Metric_Histogram:
		m.Data = &metricspb.Metric_Histogram{Histogram: &metricspb.Histogram{
			AggregationTemporality: d.Histogram.GetAggregationTemporality(),
		}}
	case *metricspb.Metric_ExponentialHistogram:
		m.Data = &metricspb.Metric_ExponentialHistogram{ExponentialHistogram: &metricspb.ExponentialHistogram{
			AggregationTemporality: d.ExponentialHistogram.GetAggregationTemporality(),
		}}
	case *metricspb.Metric_Summary:
		m.Data = &metricspb.Metric_Summary{Summary: &metricspb.Summary{}}
	}
	return m
}

// appendDataPoint adds dp to m; dp must be of m's data point type.
func appendDataPoint(m *metricspb.Metric, dp any) {
	switch d := m.Data.(type) {
	case *metricspb.Metric_Gauge:
		if p, ok := dp.(*metricspb.NumberDataPoint); ok {
			d.Gauge.DataPoints = append(d.Gauge.DataPoints, p)
		}
	case *metricspb.Metric_Sum:
		if p, ok := dp.(*metricspb.NumberDataPoint); ok {
			d.Sum.DataPoints = append(d.Sum.DataPoints, p)
		}
	case *metricspb.Metric_Histogram:
		if p, ok := dp.(*metricspb.HistogramDataPoint); ok {
			d.Histogram.DataPoints = append(d.Histogram.DataPoints, p)
		}
	case *metricspb.Metric_ExponentialHistogram:
		if p, ok := dp.(*metricspb.ExponentialHistogramDataPoint); ok {
			d.ExponentialHistogram.DataPoints = append(d.ExponentialHistogram.DataPoints, p)
		}
	case *metricspb.Metric_Summary:
		if p, ok := dp.(*metricspb.SummaryDataPoint); ok {
			d.Summary.DataPoints = append(d.Summary.DataPoints, p)
		}
	}
}

// NewRequest returns an empty export request of the signal.
func NewRequest(sig Signal) proto.Message {
	switch sig {
	case Traces:
		return &coltracepb.ExportTraceServiceRequest{}
	case Metrics:
		return &colmetricspb.ExportMetricsServiceRequest{}
	case Profiles:
		return &colprofilespb.ExportProfilesServiceRequest{}
	default:
		return &collogspb.ExportLogsServiceRequest{}
	}
}

// Merge appends the resource entries of src to dst (same signal).
func Merge(dst, src proto.Message) {
	switch d := dst.(type) {
	case *coltracepb.ExportTraceServiceRequest:
		if s, ok := src.(*coltracepb.ExportTraceServiceRequest); ok {
			d.ResourceSpans = append(d.ResourceSpans, s.GetResourceSpans()...)
		}
	case *colmetricspb.ExportMetricsServiceRequest:
		if s, ok := src.(*colmetricspb.ExportMetricsServiceRequest); ok {
			d.ResourceMetrics = append(d.ResourceMetrics, s.GetResourceMetrics()...)
		}
	case *collogspb.ExportLogsServiceRequest:
		if s, ok := src.(*collogspb.ExportLogsServiceRequest); ok {
			d.ResourceLogs = append(d.ResourceLogs, s.GetResourceLogs()...)
		}
	case *colprofilespb.ExportProfilesServiceRequest:
		if s, ok := src.(*colprofilespb.ExportProfilesServiceRequest); ok {
			mergeProfiles(d, s)
		}
	}
}

// CountItems returns the number of spans, data points, log records or
// profiles.
func CountItems(msg proto.Message) int {
	switch m := msg.(type) {
	case *coltracepb.ExportTraceServiceRequest:
		return CountTraces(m)
	case *colmetricspb.ExportMetricsServiceRequest:
		return CountMetrics(m)
	case *collogspb.ExportLogsServiceRequest:
		return CountLogs(m)
	case *colprofilespb.ExportProfilesServiceRequest:
		return CountProfiles(m)
	}
	return 0
}

// Walk calls fn for every item of any export request. fn can keep the
// views.
func Walk(msg proto.Message, fn func(*View)) { walk(msg, newView, fn) }

// Scan is Walk with one view for all items: fn must not keep v after it
// returns (View.Copy keeps it). Scan allocates less than Walk. raw is the
// encoding of msg, or nil.
func Scan(msg proto.Message, raw *Raw, fn func(*View)) {
	var one View
	n := 0
	walk(msg, func(v View) *View {
		// All inspectors ask for the service of each item.
		if n > 0 && v.Resource == one.Resource {
			v.service = one.service
		} else {
			v.service = ServiceOf(v.Resource.GetAttributes())
		}
		v.hasService = true
		one = v
		one.raw, one.index = raw, n
		n++
		return &one
	}, fn)
}

func newView(v View) *View { return &v }

func walk(msg proto.Message, mk func(View) *View, fn func(*View)) {
	switch m := msg.(type) {
	case *coltracepb.ExportTraceServiceRequest:
		walkTraces(m, mk, fn)
	case *colmetricspb.ExportMetricsServiceRequest:
		walkMetrics(m, mk, fn)
	case *collogspb.ExportLogsServiceRequest:
		walkLogs(m, mk, fn)
	case *colprofilespb.ExportProfilesServiceRequest:
		walkProfiles(m, mk, fn)
	}
}

func buckets(b *metricspb.ExponentialHistogramDataPoint_Buckets) map[string]any {
	return map[string]any{"offset": b.GetOffset(), "bucket_counts": b.GetBucketCounts()}
}

// keyAttributes is the attributes key of the flattened item maps.
const keyAttributes = "attributes"

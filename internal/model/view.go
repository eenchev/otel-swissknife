package model

import (
	"encoding/hex"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/numutil"
	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

// View is a flat, read-only look at one OTLP item: a span, one metric data
// point, or one log record, together with its resource and scope.
type View struct {
	Signal   Signal
	Resource *resourcepb.Resource
	Scope    *commonpb.InstrumentationScope
	// Name is what the name filter matches: span name, metric name, or the
	// log body (event name when the body is empty).
	Name string
	// Type is the span kind, metric type or log severity class.
	Type string
	// Error is true for spans with status ERROR and logs with severity >= ERROR.
	Error bool
	// Attrs are the item's own attributes (span / data point / log record).
	Attrs []*commonpb.KeyValue

	span   *tracepb.Span
	metric *metricspb.Metric
	dp     any
	log    *logspb.LogRecord
}

// Service returns the resource's service.name, or "" if missing.
func (v *View) Service() string {
	if val, ok := LookupAttr(v.Resource.GetAttributes(), "service.name"); ok {
		return AnyToString(val)
	}
	return ""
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
	for _, rs := range req.GetResourceSpans() {
		for _, ss := range rs.GetScopeSpans() {
			for _, sp := range ss.GetSpans() {
				fn(&View{
					Signal:   Traces,
					Resource: rs.GetResource(),
					Scope:    ss.GetScope(),
					Name:     sp.GetName(),
					Type:     spanKind(sp.GetKind()),
					Error:    sp.GetStatus().GetCode() == tracepb.Status_STATUS_CODE_ERROR,
					Attrs:    sp.GetAttributes(),
					span:     sp,
				})
			}
		}
	}
}

// WalkMetrics calls fn for every data point of the request.
func WalkMetrics(req *colmetricspb.ExportMetricsServiceRequest, fn func(*View)) {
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
					fn(&v)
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
func WalkLogs(req *collogspb.ExportLogsServiceRequest, fn func(*View)) {
	for _, rl := range req.GetResourceLogs() {
		for _, sl := range rl.GetScopeLogs() {
			for _, lr := range sl.GetLogRecords() {
				name := AnyToString(lr.GetBody())
				if name == "" {
					name = lr.GetEventName()
				}
				sev := lr.GetSeverityNumber()
				fn(&View{
					Signal:   Logs,
					Resource: rl.GetResource(),
					Scope:    sl.GetScope(),
					Name:     name,
					Type:     SeverityClass(sev),
					Error:    sev >= logspb.SeverityNumber_SEVERITY_NUMBER_ERROR,
					Attrs:    lr.GetAttributes(),
					log:      lr,
				})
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
	return
}

// CountMetrics returns the number of data points.
func CountMetrics(req *colmetricspb.ExportMetricsServiceRequest) (n int) {
	WalkMetrics(req, func(*View) { n++ })
	return
}

// CountLogs returns the number of log records.
func CountLogs(req *collogspb.ExportLogsServiceRequest) (n int) {
	for _, rl := range req.GetResourceLogs() {
		for _, sl := range rl.GetScopeLogs() {
			n += len(sl.GetLogRecords())
		}
	}
	return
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
	}
	return "unspecified"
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
	return "unspecified"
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
		"name":       v.Scope.GetName(),
		"version":    v.Scope.GetVersion(),
		"attributes": AttrsToMap(v.Scope.GetAttributes()),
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
	}
	return nil
}

func spanMap(sp *tracepb.Span) map[string]any {
	events := make([]map[string]any, 0, len(sp.GetEvents()))
	for _, e := range sp.GetEvents() {
		events = append(events, map[string]any{
			"name":       e.GetName(),
			"time":       ts(e.GetTimeUnixNano()),
			"attributes": AttrsToMap(e.GetAttributes()),
		})
	}
	links := make([]map[string]any, 0, len(sp.GetLinks()))
	for _, l := range sp.GetLinks() {
		links = append(links, map[string]any{
			"trace_id":   hexID(l.GetTraceId()),
			"span_id":    hexID(l.GetSpanId()),
			"attributes": AttrsToMap(l.GetAttributes()),
		})
	}
	var durMs float64
	if sp.GetEndTimeUnixNano() >= sp.GetStartTimeUnixNano() {
		durMs = float64(sp.GetEndTimeUnixNano()-sp.GetStartTimeUnixNano()) / 1e6
	}
	return map[string]any{
		"name":           sp.GetName(),
		"kind":           spanKind(sp.GetKind()),
		"trace_id":       hexID(sp.GetTraceId()),
		"span_id":        hexID(sp.GetSpanId()),
		"parent_span_id": hexID(sp.GetParentSpanId()),
		"trace_state":    sp.GetTraceState(),
		"start_time":     ts(sp.GetStartTimeUnixNano()),
		"end_time":       ts(sp.GetEndTimeUnixNano()),
		"duration_ms":    durMs,
		"status": map[string]any{
			"code":    strings.TrimPrefix(sp.GetStatus().GetCode().String(), "STATUS_CODE_"),
			"message": sp.GetStatus().GetMessage(),
		},
		"attributes":               AttrsToMap(sp.GetAttributes()),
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
		out["sum"] = p.GetSum()
		q := make([]map[string]any, 0, len(p.GetQuantileValues()))
		for _, qv := range p.GetQuantileValues() {
			q = append(q, map[string]any{"quantile": qv.GetQuantile(), "value": qv.GetValue()})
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
	out["attributes"] = AttrsToMap(p.GetAttributes())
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
		out["value"] = val.AsDouble
	}
	out["exemplars"] = len(p.GetExemplars())
}

// setOpt sets out[k] when the optional field is present.
func setOpt(out map[string]any, k string, v *float64) {
	if v != nil {
		out[k] = *v
	}
}

func histogramPointMap(out map[string]any, p *metricspb.HistogramDataPoint) {
	pointCommon(out, p)
	out["count"] = p.GetCount()
	setOpt(out, "sum", p.Sum)
	setOpt(out, "min", p.Min)
	setOpt(out, "max", p.Max)
	out["bucket_counts"] = p.GetBucketCounts()
	out["explicit_bounds"] = p.GetExplicitBounds()
	out["exemplars"] = len(p.GetExemplars())
}

func expHistogramPointMap(out map[string]any, p *metricspb.ExponentialHistogramDataPoint) {
	pointCommon(out, p)
	out["count"] = p.GetCount()
	setOpt(out, "sum", p.Sum)
	setOpt(out, "min", p.Min)
	setOpt(out, "max", p.Max)
	out["scale"] = p.GetScale()
	out["zero_count"] = p.GetZeroCount()
	out["positive"] = map[string]any{"offset": p.GetPositive().GetOffset(), "bucket_counts": p.GetPositive().GetBucketCounts()}
	out["negative"] = map[string]any{"offset": p.GetNegative().GetOffset(), "bucket_counts": p.GetNegative().GetBucketCounts()}
	out["exemplars"] = len(p.GetExemplars())
}

func temporality(t metricspb.AggregationTemporality) string {
	return strings.ToLower(strings.TrimPrefix(t.String(), "AGGREGATION_TEMPORALITY_"))
}

func logMap(lr *logspb.LogRecord) map[string]any {
	return map[string]any{
		"time":            ts(lr.GetTimeUnixNano()),
		"observed_time":   ts(lr.GetObservedTimeUnixNano()),
		"severity_number": int32(lr.GetSeverityNumber()),
		"severity_text":   lr.GetSeverityText(),
		"severity_class":  SeverityClass(lr.GetSeverityNumber()),
		"event_name":      lr.GetEventName(),
		"body":            AnyToGo(lr.GetBody()),
		"attributes":      AttrsToMap(lr.GetAttributes()),
		"trace_id":        hexID(lr.GetTraceId()),
		"span_id":         hexID(lr.GetSpanId()),
		"flags":           lr.GetFlags(),
	}
}

// Span returns the span of a traces view (nil otherwise).
func (v *View) Span() *tracepb.Span { return v.span }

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
	}
	return buildLogs(views)
}

// rsKey and ssKey group items by resource, and by resource and scope.
type rsKey struct {
	r *resourcepb.Resource
}

type ssKey struct {
	r *resourcepb.Resource
	s *commonpb.InstrumentationScope
}

func buildTraces(views []*View) proto.Message {
	req := &coltracepb.ExportTraceServiceRequest{}
	rs := map[rsKey]*tracepb.ResourceSpans{}
	ss := map[ssKey]*tracepb.ScopeSpans{}
	for _, v := range views {
		r := rs[rsKey{v.Resource}]
		if r == nil {
			r = &tracepb.ResourceSpans{Resource: v.Resource}
			rs[rsKey{v.Resource}] = r
			req.ResourceSpans = append(req.ResourceSpans, r)
		}
		s := ss[ssKey{v.Resource, v.Scope}]
		if s == nil {
			s = &tracepb.ScopeSpans{Scope: v.Scope}
			ss[ssKey{v.Resource, v.Scope}] = s
			r.ScopeSpans = append(r.ScopeSpans, s)
		}
		s.Spans = append(s.Spans, v.span)
	}
	return req
}

func buildLogs(views []*View) proto.Message {
	req := &collogspb.ExportLogsServiceRequest{}
	rl := map[rsKey]*logspb.ResourceLogs{}
	sl := map[ssKey]*logspb.ScopeLogs{}
	for _, v := range views {
		r := rl[rsKey{v.Resource}]
		if r == nil {
			r = &logspb.ResourceLogs{Resource: v.Resource}
			rl[rsKey{v.Resource}] = r
			req.ResourceLogs = append(req.ResourceLogs, r)
		}
		s := sl[ssKey{v.Resource, v.Scope}]
		if s == nil {
			s = &logspb.ScopeLogs{Scope: v.Scope}
			sl[ssKey{v.Resource, v.Scope}] = s
			r.ScopeLogs = append(r.ScopeLogs, s)
		}
		s.LogRecords = append(s.LogRecords, v.log)
	}
	return req
}

func buildMetrics(views []*View) proto.Message {
	req := &colmetricspb.ExportMetricsServiceRequest{}
	rm := map[rsKey]*metricspb.ResourceMetrics{}
	sm := map[ssKey]*metricspb.ScopeMetrics{}
	type mKey struct {
		s *metricspb.ScopeMetrics
		m *metricspb.Metric
	}
	ms := map[mKey]*metricspb.Metric{}
	for _, v := range views {
		r := rm[rsKey{v.Resource}]
		if r == nil {
			r = &metricspb.ResourceMetrics{Resource: v.Resource}
			rm[rsKey{v.Resource}] = r
			req.ResourceMetrics = append(req.ResourceMetrics, r)
		}
		s := sm[ssKey{v.Resource, v.Scope}]
		if s == nil {
			s = &metricspb.ScopeMetrics{Scope: v.Scope}
			sm[ssKey{v.Resource, v.Scope}] = s
			r.ScopeMetrics = append(r.ScopeMetrics, s)
		}
		m := ms[mKey{s, v.metric}]
		if m == nil {
			m = emptyMetricLike(v.metric)
			ms[mKey{s, v.metric}] = m
			s.Metrics = append(s.Metrics, m)
		}
		appendDataPoint(m, v.dp)
	}
	return req
}

// emptyMetricLike copies m's identity and data settings, without points.
func emptyMetricLike(src *metricspb.Metric) *metricspb.Metric {
	m := &metricspb.Metric{Name: src.GetName(), Description: src.GetDescription(), Unit: src.GetUnit(), Metadata: src.GetMetadata()}
	switch d := src.GetData().(type) {
	case *metricspb.Metric_Gauge:
		m.Data = &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{}}
	case *metricspb.Metric_Sum:
		m.Data = &metricspb.Metric_Sum{Sum: &metricspb.Sum{AggregationTemporality: d.Sum.GetAggregationTemporality(), IsMonotonic: d.Sum.GetIsMonotonic()}}
	case *metricspb.Metric_Histogram:
		m.Data = &metricspb.Metric_Histogram{Histogram: &metricspb.Histogram{AggregationTemporality: d.Histogram.GetAggregationTemporality()}}
	case *metricspb.Metric_ExponentialHistogram:
		m.Data = &metricspb.Metric_ExponentialHistogram{ExponentialHistogram: &metricspb.ExponentialHistogram{AggregationTemporality: d.ExponentialHistogram.GetAggregationTemporality()}}
	case *metricspb.Metric_Summary:
		m.Data = &metricspb.Metric_Summary{Summary: &metricspb.Summary{}}
	}
	return m
}

func appendDataPoint(m *metricspb.Metric, dp any) {
	switch d := m.Data.(type) {
	case *metricspb.Metric_Gauge:
		d.Gauge.DataPoints = append(d.Gauge.DataPoints, dp.(*metricspb.NumberDataPoint))
	case *metricspb.Metric_Sum:
		d.Sum.DataPoints = append(d.Sum.DataPoints, dp.(*metricspb.NumberDataPoint))
	case *metricspb.Metric_Histogram:
		d.Histogram.DataPoints = append(d.Histogram.DataPoints, dp.(*metricspb.HistogramDataPoint))
	case *metricspb.Metric_ExponentialHistogram:
		d.ExponentialHistogram.DataPoints = append(d.ExponentialHistogram.DataPoints, dp.(*metricspb.ExponentialHistogramDataPoint))
	case *metricspb.Metric_Summary:
		d.Summary.DataPoints = append(d.Summary.DataPoints, dp.(*metricspb.SummaryDataPoint))
	}
}

// NewRequest returns an empty export request of the signal.
func NewRequest(sig Signal) proto.Message {
	switch sig {
	case Traces:
		return &coltracepb.ExportTraceServiceRequest{}
	case Metrics:
		return &colmetricspb.ExportMetricsServiceRequest{}
	}
	return &collogspb.ExportLogsServiceRequest{}
}

// Merge appends the resource entries of src to dst (same signal).
func Merge(dst, src proto.Message) {
	switch d := dst.(type) {
	case *coltracepb.ExportTraceServiceRequest:
		d.ResourceSpans = append(d.ResourceSpans, src.(*coltracepb.ExportTraceServiceRequest).GetResourceSpans()...)
	case *colmetricspb.ExportMetricsServiceRequest:
		d.ResourceMetrics = append(d.ResourceMetrics, src.(*colmetricspb.ExportMetricsServiceRequest).GetResourceMetrics()...)
	case *collogspb.ExportLogsServiceRequest:
		d.ResourceLogs = append(d.ResourceLogs, src.(*collogspb.ExportLogsServiceRequest).GetResourceLogs()...)
	}
}

// CountItems returns the number of spans, data points or log records.
func CountItems(msg proto.Message) int {
	switch m := msg.(type) {
	case *coltracepb.ExportTraceServiceRequest:
		return CountTraces(m)
	case *colmetricspb.ExportMetricsServiceRequest:
		return CountMetrics(m)
	case *collogspb.ExportLogsServiceRequest:
		return CountLogs(m)
	}
	return 0
}

// Walk calls fn for every item of any export request.
func Walk(msg proto.Message, fn func(*View)) {
	switch m := msg.(type) {
	case *coltracepb.ExportTraceServiceRequest:
		WalkTraces(m, fn)
	case *colmetricspb.ExportMetricsServiceRequest:
		WalkMetrics(m, fn)
	case *collogspb.ExportLogsServiceRequest:
		WalkLogs(m, fn)
	}
}

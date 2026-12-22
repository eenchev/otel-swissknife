package bridge

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/klauspost/compress/s2"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/encoding/protowire"
)

// RemoteWriteV2 is the content type parameter of remote write 2.0.
const RemoteWriteV2 = "io.prometheus.write.v2.Request"

type promSample struct {
	value float64
	ms    int64
}

type promExemplar struct {
	labels [][2]string
	value  float64
	ms     int64
}

type promSeries struct {
	labels     [][2]string
	samples    []promSample
	histograms []promHist
	exemplars  []promExemplar
	// v2 metadata: type (1 counter, 2 gauge, 3 histogram, ...), help, unit.
	mtype      uint64
	help, unit string
}

// WriteStats counts what a remote-write request carried, for the 2.0
// response headers.
type WriteStats struct{ Samples, Histograms, Exemplars int }

// PrometheusRemoteWrite converts a snappy-compressed remote-write
// request: 1.0 (prometheus.WriteRequest) or, when version2 is set, 2.0
// (io.prometheus.write.v2.Request). Float samples become gauge data
// points, or cumulative monotonic sums for counters (2.0 metadata, or a
// name ending in _total); native histograms become exponential
// histograms, or explicit-bucket histograms for custom buckets. job and
// instance become service.name and service.instance.id.
func PrometheusRemoteWrite(compressed []byte, maxBytes int, version2 bool) (
	*colmetricspb.ExportMetricsServiceRequest, WriteStats, error,
) {
	n, err := s2.DecodedLen(compressed)
	if err != nil {
		return nil, WriteStats{}, fmt.Errorf("remote write: snappy: %w", err)
	}
	if n > maxBytes {
		return nil, WriteStats{}, errors.New("remote write: request too large")
	}
	data, err := s2.Decode(nil, compressed)
	if err != nil {
		return nil, WriteStats{}, fmt.Errorf("remote write: snappy: %w", err)
	}
	var series []promSeries
	if version2 {
		series, err = writeRequestV2(data)
	} else {
		series, err = writeRequest(data)
	}
	if err != nil {
		return nil, WriteStats{}, fmt.Errorf("remote write: %w", err)
	}
	if err := checkBuckets(series); err != nil {
		return nil, WriteStats{}, fmt.Errorf("remote write: %w", err)
	}
	req, st := promToOTLP(series)
	return req, st, nil
}

// fields walks a protobuf message, calling fn for each field. For varint
// and fixed64 fields x holds the value; for bytes fields v.
func fields(b []byte, fn func(num protowire.Number, typ protowire.Type, v []byte, x uint64) error) error {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return protowire.ParseError(n)
		}
		b = b[n:]
		var v []byte
		var x uint64
		switch typ {
		case protowire.BytesType:
			v, n = protowire.ConsumeBytes(b)
		case protowire.Fixed64Type:
			x, n = protowire.ConsumeFixed64(b)
		case protowire.VarintType:
			x, n = protowire.ConsumeVarint(b)
		default:
			n = protowire.ConsumeFieldValue(num, typ, b)
		}
		if n < 0 {
			return protowire.ParseError(n)
		}
		b = b[n:]
		if err := fn(num, typ, v, x); err != nil {
			return err
		}
	}
	return nil
}

// repeated reads a repeated scalar field, packed or not: varints for
// varint fields, fixed64 for doubles.
func repeated(typ protowire.Type, v []byte, x uint64, fixed bool) ([]uint64, error) {
	if typ != protowire.BytesType {
		return []uint64{x}, nil
	}
	var out []uint64
	for len(v) > 0 {
		var n int
		var e uint64
		if fixed {
			e, n = protowire.ConsumeFixed64(v)
		} else {
			e, n = protowire.ConsumeVarint(v)
		}
		if n < 0 {
			return nil, protowire.ParseError(n)
		}
		out = append(out, e)
		v = v[n:]
	}
	return out, nil
}

// writeRequest decodes 1.0: WriteRequest{1: TimeSeries{1: Label{1 name,
// 2 value}, 2: Sample{1 value, 2 timestamp}, 3: Exemplar{1 labels,
// 2 value, 3 timestamp}, 4: Histogram}}.
func writeRequest(b []byte) ([]promSeries, error) {
	var out []promSeries
	err := fields(b, func(num protowire.Number, typ protowire.Type, v []byte, _ uint64) error {
		if num != 1 || typ != protowire.BytesType {
			return nil
		}
		var s promSeries
		err := fields(v, func(num protowire.Number, typ protowire.Type, v []byte, _ uint64) error {
			if typ != protowire.BytesType {
				return nil
			}
			var err error
			switch int(num) {
			case 1:
				var l [2]string
				l, err = label(v)
				s.labels = append(s.labels, l)
			case 2:
				var smp promSample
				smp, err = sample(v)
				s.samples = append(s.samples, smp)
			case 3:
				var e promExemplar
				e, err = exemplarV1(v)
				s.exemplars = append(s.exemplars, e)
			case 4:
				var h promHist
				h, err = histogram(v)
				s.histograms = append(s.histograms, h)
			}
			return err
		})
		out = append(out, s)
		return err
	})
	return out, err
}

func label(b []byte) ([2]string, error) {
	var l [2]string
	err := fields(b, func(num protowire.Number, typ protowire.Type, v []byte, _ uint64) error {
		if (num == 1 || num == 2) && typ == protowire.BytesType {
			l[num-1] = string(v)
		}
		return nil
	})
	return l, err
}

// sample reads Sample{1 double value, 2 int64 timestamp ms}.
func sample(b []byte) (promSample, error) {
	var smp promSample
	err := fields(b, func(num protowire.Number, typ protowire.Type, _ []byte, x uint64) error {
		switch {
		case num == 1 && typ == protowire.Fixed64Type:
			smp.value = math.Float64frombits(x)
		case num == 2 && typ == protowire.VarintType:
			smp.ms = int64(x) //nolint:gosec // int64 on the wire
		}
		return nil
	})
	return smp, err
}

func exemplarV1(b []byte) (promExemplar, error) {
	var e promExemplar
	err := fields(b, func(num protowire.Number, typ protowire.Type, v []byte, x uint64) error {
		var err error
		switch {
		case num == 1 && typ == protowire.BytesType:
			var l [2]string
			l, err = label(v)
			e.labels = append(e.labels, l)
		case num == 2 && typ == protowire.Fixed64Type:
			e.value = math.Float64frombits(x)
		case num == 3 && typ == protowire.VarintType:
			e.ms = int64(x) //nolint:gosec // int64 on the wire
		}
		return err
	})
	return e, err
}

type promResource struct {
	rm      *metricspb.ResourceMetrics
	metrics map[string]*metricspb.Metric
}

type promConverter struct {
	req   *colmetricspb.ExportMetricsServiceRequest
	byRes map[[2]string]*promResource
	stats WriteStats
}

func promToOTLP(series []promSeries) (*colmetricspb.ExportMetricsServiceRequest, WriteStats) {
	c := &promConverter{req: &colmetricspb.ExportMetricsServiceRequest{}, byRes: map[[2]string]*promResource{}}
	for i := range series {
		c.series(&series[i])
	}
	return c.req, c.stats
}

func splitLabels(labels [][2]string) (name, job, instance string, attrs []*commonpb.KeyValue) {
	for _, l := range labels {
		switch l[0] {
		case "__name__":
			name = l[1]
		case "job":
			job = l[1]
		case "instance":
			instance = l[1]
		default:
			attrs = append(attrs, str(l[0], l[1]))
		}
	}
	return name, job, instance, attrs
}

func (c *promConverter) resource(job, instance string) *promResource {
	key := [2]string{job, instance}
	if pr := c.byRes[key]; pr != nil {
		return pr
	}
	res := resource(job)
	if instance != "" {
		res.Attributes = append(res.Attributes, str("service.instance.id", instance))
	}
	scope := &commonpb.InstrumentationScope{Name: "prometheus-remote-write"}
	pr := &promResource{
		rm:      &metricspb.ResourceMetrics{Resource: res, ScopeMetrics: []*metricspb.ScopeMetrics{{Scope: scope}}},
		metrics: map[string]*metricspb.Metric{},
	}
	c.byRes[key] = pr
	c.req.ResourceMetrics = append(c.req.ResourceMetrics, pr.rm)
	return pr
}

func (c *promConverter) series(s *promSeries) {
	name, job, instance, attrs := splitLabels(s.labels)
	pr := c.resource(job, instance)
	if len(s.samples) > 0 {
		m := pr.metric(name, s, false)
		var last *metricspb.NumberDataPoint
		for _, smp := range s.samples {
			last = &metricspb.NumberDataPoint{Attributes: attrs, TimeUnixNano: msToNanos(smp.ms)}
			if stale(smp.value) {
				last.Flags = noRecordedValue
			} else {
				last.Value = &metricspb.NumberDataPoint_AsDouble{AsDouble: smp.value}
			}
			if sum := m.GetSum(); sum != nil {
				sum.DataPoints = append(sum.DataPoints, last)
			} else {
				m.GetGauge().DataPoints = append(m.GetGauge().DataPoints, last)
			}
		}
		last.Exemplars = exemplars(s.exemplars)
		c.stats.Samples += len(s.samples)
	}
	for _, h := range s.histograms {
		addHistogram(pr.metric(name, s, true), &h, attrs)
	}
	c.stats.Histograms += len(s.histograms)
	c.stats.Exemplars += len(s.exemplars)
}

// noRecordedValue is the flag of an OTLP data point without a value.
const noRecordedValue = uint32(metricspb.DataPointFlags_DATA_POINT_FLAGS_NO_RECORDED_VALUE_MASK)

// stale reports whether v is the staleness marker of Prometheus, a special
// NaN: the series ended.
func stale(v float64) bool { return math.Float64bits(v) == 0x7ff0000000000002 }

func msToNanos(ms int64) uint64 { return micros(ms * 1000) }

// exemplars maps Prometheus exemplars; trace_id and span_id labels (hex)
// become the exemplar's trace context.
func exemplars(in []promExemplar) []*metricspb.Exemplar {
	out := make([]*metricspb.Exemplar, 0, len(in))
	for _, e := range in {
		ex := &metricspb.Exemplar{
			TimeUnixNano: msToNanos(e.ms), Value: &metricspb.Exemplar_AsDouble{AsDouble: e.value},
		}
		for _, l := range e.labels {
			switch l[0] {
			case "trace_id", "traceID":
				ex.TraceId, _ = hexID(l[1], 16)
			case "span_id", "spanID":
				ex.SpanId, _ = hexID(l[1], 8)
			default:
				ex.FilteredAttributes = append(ex.FilteredAttributes, str(l[0], l[1]))
			}
		}
		out = append(out, ex)
	}
	return out
}

func (pr *promResource) metric(name string, s *promSeries, hist bool) *metricspb.Metric {
	key := name
	if hist {
		key += "\x00histogram"
	}
	if m, ok := pr.metrics[key]; ok {
		return m
	}
	m := &metricspb.Metric{Name: name, Description: s.help, Unit: s.unit}
	cumulative := metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE
	switch {
	case hist:
		// The kind (exponential or explicit) is set by the first histogram.
	case s.mtype == 1 || (s.mtype == 0 && strings.HasSuffix(name, "_total")):
		m.Data = &metricspb.Metric_Sum{Sum: &metricspb.Sum{IsMonotonic: true, AggregationTemporality: cumulative}}
	default:
		m.Data = &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{}}
	}
	pr.metrics[key] = m
	sm := pr.rm.ScopeMetrics[0]
	sm.Metrics = append(sm.Metrics, m)
	return m
}

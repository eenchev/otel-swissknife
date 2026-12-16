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

type promSample struct {
	value float64
	ms    int64
}

type promSeries struct {
	labels  [][2]string
	samples []promSample
}

// PrometheusRemoteWrite converts a snappy-compressed remote-write 1.0
// WriteRequest. Every sample becomes a gauge data point, or a cumulative
// monotonic sum for names ending in _total; job and instance become the
// resource's service.name and service.instance.id.
func PrometheusRemoteWrite(compressed []byte, maxBytes int) (*colmetricspb.ExportMetricsServiceRequest, error) {
	n, err := s2.DecodedLen(compressed)
	if err != nil {
		return nil, fmt.Errorf("remote write: snappy: %w", err)
	}
	if n > maxBytes {
		return nil, errors.New("remote write: request too large")
	}
	data, err := s2.Decode(nil, compressed)
	if err != nil {
		return nil, fmt.Errorf("remote write: snappy: %w", err)
	}
	series, err := writeRequest(data)
	if err != nil {
		return nil, fmt.Errorf("remote write: %w", err)
	}
	return promToOTLP(series), nil
}

// fields walks a protobuf message, calling fn for each field.
func fields(b []byte, fn func(num protowire.Number, typ protowire.Type, v []byte, fixed uint64) error) error {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return protowire.ParseError(n)
		}
		b = b[n:]
		var v []byte
		var fixed uint64
		switch typ {
		case protowire.BytesType:
			v, n = protowire.ConsumeBytes(b)
		case protowire.Fixed64Type:
			fixed, n = protowire.ConsumeFixed64(b)
		case protowire.VarintType:
			fixed, n = protowire.ConsumeVarint(b)
		default:
			n = protowire.ConsumeFieldValue(num, typ, b)
		}
		if n < 0 {
			return protowire.ParseError(n)
		}
		b = b[n:]
		if err := fn(num, typ, v, fixed); err != nil {
			return err
		}
	}
	return nil
}

// writeRequest decodes WriteRequest{1: repeated TimeSeries{1: Label{1
// name, 2 value}, 2: Sample{1 double value, 2 int64 timestamp ms}}}.
func writeRequest(b []byte) ([]promSeries, error) {
	var out []promSeries
	err := fields(b, func(num protowire.Number, typ protowire.Type, v []byte, _ uint64) error {
		if num != 1 || typ != protowire.BytesType {
			return nil
		}
		var s promSeries
		err := fields(v, func(num protowire.Number, typ protowire.Type, v []byte, _ uint64) error {
			switch {
			case num == 1 && typ == protowire.BytesType:
				var l [2]string
				err := fields(v, func(num protowire.Number, typ protowire.Type, v []byte, _ uint64) error {
					if (num == 1 || num == 2) && typ == protowire.BytesType {
						l[num-1] = string(v)
					}
					return nil
				})
				s.labels = append(s.labels, l)
				return err
			case num == 2 && typ == protowire.BytesType:
				var smp promSample
				err := fields(v, func(num protowire.Number, typ protowire.Type, _ []byte, x uint64) error {
					switch {
					case num == 1 && typ == protowire.Fixed64Type:
						smp.value = math.Float64frombits(x)
					case num == 2 && typ == protowire.VarintType:
						smp.ms = int64(x) //nolint:gosec // int64 on the wire
					}
					return nil
				})
				s.samples = append(s.samples, smp)
				return err
			}
			return nil
		})
		out = append(out, s)
		return err
	})
	return out, err
}

type promResource struct {
	rm      *metricspb.ResourceMetrics
	metrics map[string]*metricspb.Metric
}

func promToOTLP(series []promSeries) *colmetricspb.ExportMetricsServiceRequest {
	req := &colmetricspb.ExportMetricsServiceRequest{}
	byRes := map[[2]string]*promResource{}
	scope := &commonpb.InstrumentationScope{Name: "prometheus-remote-write"}
	for _, s := range series {
		var name, job, instance string
		var attrs []*commonpb.KeyValue
		for _, l := range s.labels {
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
		pr := byRes[[2]string{job, instance}]
		if pr == nil {
			res := resource(job)
			if instance != "" {
				res.Attributes = append(res.Attributes, str("service.instance.id", instance))
			}
			pr = &promResource{
				rm:      &metricspb.ResourceMetrics{Resource: res, ScopeMetrics: []*metricspb.ScopeMetrics{{Scope: scope}}},
				metrics: map[string]*metricspb.Metric{},
			}
			byRes[[2]string{job, instance}] = pr
			req.ResourceMetrics = append(req.ResourceMetrics, pr.rm)
		}
		m := pr.metric(name)
		for _, smp := range s.samples {
			dp := &metricspb.NumberDataPoint{
				Attributes: attrs, TimeUnixNano: micros(smp.ms * 1000),
				Value: &metricspb.NumberDataPoint_AsDouble{AsDouble: smp.value},
			}
			if sum := m.GetSum(); sum != nil {
				sum.DataPoints = append(sum.DataPoints, dp)
			} else {
				m.GetGauge().DataPoints = append(m.GetGauge().DataPoints, dp)
			}
		}
	}
	return req
}

func (pr *promResource) metric(name string) *metricspb.Metric {
	if m, ok := pr.metrics[name]; ok {
		return m
	}
	m := &metricspb.Metric{Name: name, Data: &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{}}}
	if strings.HasSuffix(name, "_total") {
		m.Data = &metricspb.Metric_Sum{Sum: &metricspb.Sum{
			IsMonotonic: true, AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE,
		}}
	}
	pr.metrics[name] = m
	sm := pr.rm.ScopeMetrics[0]
	sm.Metrics = append(sm.Metrics, m)
	return m
}

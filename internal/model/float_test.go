package model

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
)

// JSON has no NaN and no infinities: without a replacement, one item with
// them breaks the whole list that holds it.
func TestItemNotFinite(t *testing.T) {
	nan, inf, neg := math.NaN(), math.Inf(1), math.Inf(-1)
	attrs := []*commonpb.KeyValue{{Key: "a", Value: &commonpb.AnyValue{
		Value: &commonpb.AnyValue_DoubleValue{DoubleValue: nan},
	}}}
	ex := []*metricspb.Exemplar{{Value: &metricspb.Exemplar_AsDouble{AsDouble: inf}}}
	metrics := []*metricspb.Metric{
		{Data: &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{DataPoints: []*metricspb.NumberDataPoint{
			{Attributes: attrs, Exemplars: ex, Value: &metricspb.NumberDataPoint_AsDouble{AsDouble: neg}},
		}}}},
		{Data: &metricspb.Metric_Summary{Summary: &metricspb.Summary{DataPoints: []*metricspb.SummaryDataPoint{
			{Sum: nan, QuantileValues: []*metricspb.SummaryDataPoint_ValueAtQuantile{{Quantile: 0.5, Value: nan}}},
		}}}},
		{Data: &metricspb.Metric_Histogram{Histogram: &metricspb.Histogram{DataPoints: []*metricspb.HistogramDataPoint{
			{Sum: &nan, Min: &neg, Max: &inf, ExplicitBounds: []float64{1, inf}},
		}}}},
	}
	req := &colmetricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{
		ScopeMetrics: []*metricspb.ScopeMetrics{{Metrics: metrics}},
	}}}
	want := []string{`"value":"-Infinity"`, `"quantile":0.5,"value":"NaN"`, `"explicit_bounds":[1,"Infinity"]`}
	i := 0
	Scan(req, nil, func(v *View) {
		b, err := json.Marshal(v.Item())
		if err != nil || !strings.Contains(string(b), want[i]) {
			t.Errorf("item %d: %s, %v", i, b, err)
		}
		i++
	})
	if i != len(want) {
		t.Errorf("%d items", i)
	}
}

package spanmetrics

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"
)

func spans() []Span {
	res := map[string]any{"service.name": "checkout", "host.name": "a"}
	resB := map[string]any{"service.name": "checkout", "host.name": "b"}
	return []Span{
		{
			Name: "GET /cart", Kind: "server", Status: "UNSET", DurationMs: 3, Resource: res,
			Attrs: map[string]any{"http.route": "/cart"},
		},
		{
			Name: "GET /cart", Kind: "server", Status: "UNSET", DurationMs: 30, Resource: resB,
			Attrs: map[string]any{"http.route": "/cart"},
		},
		{
			Name: "GET /cart", Kind: "server", Status: "ERROR", DurationMs: 3000, Resource: res,
			Attrs: map[string]any{"http.route": "/cart"},
		},
		{
			Name: "SELECT", Kind: "client", Status: "OK", DurationMs: 0, Resource: res,
			Attrs: map[string]any{"db.system": "postgresql"},
		},
	}
}

func TestComputeDefaults(t *testing.T) {
	res, err := Compute(spans(), Settings{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.CallsMetric != "traces.span.metrics.calls" || res.DurationMetric != "traces.span.metrics.duration" {
		t.Errorf("names: %s %s", res.CallsMetric, res.DurationMetric)
	}
	if strings.Join(res.Dimensions, ",") != "service.name,span.name,span.kind,status.code,collector.instance.id" {
		t.Errorf("dimensions: %v", res.Dimensions)
	}
	if res.SeriesCount != 3 || res.TimeSeries != 4 || res.Calls != 4 || res.Errors != 1 || res.Spans != 4 {
		t.Errorf("counts: %+v", res)
	}
	top := res.Series[0]
	if *top.Values[1] != "GET /cart" || *top.Values[2] != "SPAN_KIND_SERVER" || *top.Values[3] != "STATUS_CODE_UNSET" {
		t.Errorf("top: %v", top.Values)
	}
	if top.Calls != 2 || top.Resources != 2 || top.Sum != 33 || len(top.BucketCounts) != 17 {
		t.Errorf("top: %+v", top)
	}
	if top.BucketCounts[1] != 1 || top.BucketCounts[5] != 1 {
		t.Errorf("buckets: %v", top.BucketCounts)
	}
	for _, s := range res.Series {
		if *s.Values[3] == "STATUS_CODE_ERROR" && (s.ErrorRate != 1 || s.P99 != 4970) {
			t.Errorf("error series: %+v", s)
		}
	}
	if !strings.Contains(res.YAML, "spanmetrics:") || strings.Contains(res.YAML, "histogram") {
		t.Errorf("yaml:\n%s", res.YAML)
	}
}

func TestComputeSettings(t *testing.T) {
	def := "none"
	st := Settings{
		Namespace:                    "spans",
		Dimensions:                   []Dimension{{Name: "http.route", Default: &def}, {Name: "db.system"}},
		ExcludeDimensions:            []string{DimStatus},
		Histogram:                    Histogram{Unit: UnitS, Buckets: []float64{0.01, 1}},
		ResourceMetricsKeyAttributes: []string{"service.name"},
	}
	res, err := Compute(spans(), st, 1)
	if err != nil {
		t.Fatal(err)
	}
	if res.CallsMetric != "spans.calls" || res.Unit != UnitS || len(res.Dimensions) != 6 {
		t.Errorf("result: %+v", res)
	}
	if res.SeriesCount != 2 || res.TimeSeries != 2 || !res.Truncated || len(res.Series) != 1 {
		t.Errorf("series: %+v", res)
	}
	top := res.Series[0]
	if top.Calls != 3 || top.Errors != 1 || *top.Values[4] != "/cart" || top.Values[5] != nil {
		t.Errorf("top: %+v %v", top, top.Values)
	}
	if fmt.Sprint(top.BucketCounts) != "[1 1 1]" || top.P50 != 0.01+0.99*0.5 {
		t.Errorf("buckets: %v %v", top.BucketCounts, top.P50)
	}
	for _, want := range []string{
		"namespace: spans", "unit: s", "- 10ms", "- 1s", "default: none",
		"- status.code", "resource_metrics_key_attributes",
	} {
		if !strings.Contains(res.YAML, want) {
			t.Errorf("yaml has no %q:\n%s", want, res.YAML)
		}
	}
}

func TestExponential(t *testing.T) {
	res, err := Compute(spans(), Settings{Histogram: Histogram{Type: Exponential, MaxSize: 4}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Bounds != nil || !strings.Contains(res.YAML, "max_size: 4") {
		t.Errorf("result: %+v", res)
	}
	for _, s := range res.Series {
		h := s.Exponential
		if h == nil || len(h.Counts) > 4 {
			t.Fatalf("histogram: %+v", h)
		}
		if *s.Values[1] == "SELECT" && (h.ZeroCount != 1 || s.P99 != 0) {
			t.Errorf("zero: %+v", h)
		}
		if *s.Values[3] == "STATUS_CODE_UNSET" {
			if s.P50 < 1 || s.P99 > 64 {
				t.Errorf("quantiles: %v %v %+v", s.P50, s.P99, h)
			}
		}
	}
	h := newExpHistogram([]float64{1.5, 1.5}, []uint64{1, 1}, 160)
	if h.Scale != maxScale || len(h.Counts) != 1 {
		t.Errorf("one bucket: %+v", h)
	}
	if q := h.quantile(0.5); math.Abs(q-1.5) > 0.001 {
		t.Errorf("q: %v", q)
	}
	if q := (&ExpHistogram{}).quantile(0.5); q != 0 {
		t.Errorf("empty: %v", q)
	}
	if q := explicitQuantile([]float64{1}, []uint64{0, 0}, 0.5); q != 0 {
		t.Errorf("empty explicit: %v", q)
	}
}

func TestInvalid(t *testing.T) {
	for _, st := range []Settings{
		{Histogram: Histogram{Type: "x"}},
		{Histogram: Histogram{Unit: "us"}},
		{Histogram: Histogram{MaxSize: -1}},
		{Histogram: Histogram{Buckets: []float64{2, 1}}},
		{ExcludeDimensions: []string{"http.route"}},
		{Dimensions: []Dimension{{Name: ""}}},
		{Dimensions: []Dimension{{Name: DimService}}},
	} {
		if _, err := Compute(nil, st, 0); err == nil {
			t.Errorf("no error for %+v", st)
		}
		if _, err := YAML(st); err == nil {
			t.Errorf("no YAML error for %+v", st)
		}
	}
}

func TestValuesAndWarnings(t *testing.T) {
	for v, want := range map[any]string{
		"a": "a", true: "true", 1.5: "1.5", int64(3): "3",
		nil: "null",
	} {
		if got := str(v); got != want {
			t.Errorf("str(%v) = %q", v, got)
		}
	}
	if got := str([]any{"x", 1.0}); got != `["x",1]` {
		t.Errorf("list: %s", got)
	}
	if got := str(func() {}); got == "" {
		t.Error("func")
	}
	many := make([]Span, 0, 1100)
	for i := range 1100 {
		many = append(many, Span{
			Name: "op " + strconv.Itoa(i), Attrs: map[string]any{"user": strconv.Itoa(i)},
			Resource: map[string]any{"service.name": ""},
		})
	}
	many = append(many, Span{Name: "no service"})
	res, err := Compute(many, Settings{Dimensions: []Dimension{{Name: "user"}}}, MaxLimit+1)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) != 4 || res.Skipped != 1 || *res.Series[0].Values[0] != "" || *res.Series[0].Values[2] != "SPAN_KIND_UNSPECIFIED" {
		t.Errorf("warnings: %v %v", res.Warnings, res.Series[0].Values)
	}
}

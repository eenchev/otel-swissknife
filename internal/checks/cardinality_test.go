package checks

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// pointsFrom is a gauge with n data points, each with its own user_id from
// first on, and the same region.
func pointsFrom(service, name string, first, n int) *colmetricspb.ExportMetricsServiceRequest {
	req := testutil.Gauge(service, name, n)
	dps := req.GetResourceMetrics()[0].GetScopeMetrics()[0].GetMetrics()[0].GetGauge().GetDataPoints()
	for i, dp := range dps {
		dp.Attributes = []*commonpb.KeyValue{
			testutil.Str("app.user_id", strconv.Itoa(first+i)), testutil.Str("app.region", "eu"),
		}
	}
	return req
}

func TestTooManySeriesNamesTheAttribute(t *testing.T) {
	c := New()
	c.SetLimits(config.Limits{MaxMetricSeries: 10})
	runSized(c, pointsFrom("shop", "http.requests", 0, 10), 1)
	runSized(c, pointsFrom("shop", "http.requests", 0, 10), 1) // the same series again
	if r := c.Report(""); len(r.Issues) != 0 {
		t.Fatalf("at the limit: %+v", r.Issues)
	}
	runSized(c, pointsFrom("shop", "http.requests", 10, 2), 1)
	runSized(c, pointsFrom("shop", "other", 0, 5), 1)
	r := c.Report("metrics")
	is := find(r, TooManySeries, "http.requests")
	if len(r.Issues) != 1 || is == nil {
		t.Fatalf("issues %+v", r.Issues)
	}
	if is.Cause != "app.user_id" || is.Max != 12 || is.Count != 2 || is.Level != "limit" || is.Where != "metric" ||
		is.Detail != "over the limit of 10 series in 1 hour" {
		t.Errorf("issue %+v", *is)
	}
	if n := c.LimitCounts("metrics")[TooManySeries]; n != 2 {
		t.Errorf("counter %d", n)
	}
}

func TestTooManyAttributeValues(t *testing.T) {
	c := New()
	c.SetLimits(config.Limits{MaxAttributeValues: 3})
	runSized(c, pointsFrom("shop", "http.requests", 0, 3), 1)
	if r := c.Report(""); len(r.Issues) != 0 {
		t.Fatalf("at the limit: %+v", r.Issues)
	}
	runSized(c, pointsFrom("shop", "http.requests", 3, 1), 1)
	for i := range 4 { // a resource attribute, on one series for each service
		runSized(c, pointsFrom(fmt.Sprint("svc-", i), "jobs", 0, 1), 1)
	}
	r := c.Report("")
	if len(r.Issues) != 2 {
		t.Fatalf("issues %+v", r.Issues)
	}
	if is := find(r, TooManyValues, "app.user_id"); is == nil || is.Where != "data point" || is.Max != 4 ||
		is.Example != "http.requests" {
		t.Errorf("data point attribute %+v", is)
	}
	if is := find(r, TooManyValues, "service.name"); is == nil || is.Where != "resource" || is.Example != "jobs" {
		t.Errorf("resource attribute %+v", is)
	}
}

// The largest limits can still be passed.
func TestCardinalityAtTheLargestLimits(t *testing.T) {
	c := New()
	lim := config.Limits{MaxMetricSeries: config.MaxMetricSeries, MaxAttributeValues: config.MaxAttributeValues}
	if err := lim.Validate(); err != nil {
		t.Fatal(err)
	}
	c.SetLimits(lim)
	runSized(c, pointsFrom("shop", "m", 0, config.MaxMetricSeries), 1)
	if find(c.Report(""), TooManySeries, "m") != nil {
		t.Error("too many series at the limit")
	}
	runSized(c, pointsFrom("shop", "m", config.MaxMetricSeries, 50), 1)
	r := c.Report("")
	if is := find(r, TooManySeries, "m"); is == nil || is.Max != config.MaxMetricSeries+1 {
		t.Errorf("series %+v", is)
	}
	if is := find(r, TooManyValues, "app.user_id"); is == nil || is.Max != config.MaxAttributeValues+1 {
		t.Errorf("values %+v", is)
	}
}

func TestCardinalityWindowStartsAgain(t *testing.T) {
	c := New()
	c.SetLimits(config.Limits{MaxMetricSeries: 3})
	runSized(c, pointsFrom("shop", "m", 0, 3), 1)
	c.window.start = time.Now().Add(-CardinalityWindow)
	runSized(c, pointsFrom("shop", "m", 3, 3), 1) // new series, in a new window
	if r := c.Report(""); len(r.Issues) != 0 {
		t.Fatalf("a new window: %+v", r.Issues)
	}
	c.Reset("traces")
	runSized(c, pointsFrom("shop", "m", 6, 1), 1)
	if r := c.Report(""); len(r.Issues) != 1 {
		t.Fatalf("a reset of the traces must not change the window: %+v", r.Issues)
	}
	c.Reset("metrics")
	runSized(c, pointsFrom("shop", "m", 0, 3), 1)
	if r := c.Report(""); len(r.Issues) != 0 {
		t.Errorf("after a reset: %+v", r.Issues)
	}
}

func TestCardinalityWindowIsBounded(t *testing.T) {
	c := New()
	c.window.rows = 4
	c.SetLimits(config.Limits{MaxMetricSeries: 1})
	for i := range 10 {
		runSized(c, pointsFrom("shop", fmt.Sprint("m", i), 0, 1), 1)
	}
	if n := len(c.window.metrics); n != 4 {
		t.Errorf("%d metrics", n)
	}
	req := pointsFrom("shop", "m0", 0, 1)
	dp := req.GetResourceMetrics()[0].GetScopeMetrics()[0].GetMetrics()[0].GetGauge().GetDataPoints()[0]
	for i := range 2 * maxWindowKeys {
		dp.Attributes = append(dp.Attributes, testutil.Str(fmt.Sprint("app.k", i), "x"))
	}
	runSized(c, req, 1)
	if n := len(c.window.metrics["m0"].values); n != maxWindowKeys {
		t.Errorf("%d keys", n)
	}
}

// The partitions of an analyzer count together: no one sees all series.
func TestPartitionsShareTheWindow(t *testing.T) {
	p, a, b := New(), NewSized(10), NewSized(10)
	for _, c := range []*Checker{a, b} {
		c.ShareWindow(p)
		c.SetLimits(config.Limits{MaxMetricSeries: 5})
	}
	runSized(a, pointsFrom("shop", "m", 0, 4), 1)
	runSized(b, pointsFrom("shop", "m", 4, 4), 1)
	r := Merge([]Report{a.Report(""), b.Report("")})
	if is := find(r, TooManySeries, "m"); is == nil || is.Max != 8 {
		t.Errorf("issues %+v", r.Issues)
	}
}

func TestTopAttribute(t *testing.T) {
	if got := (&metricWindow{}).top(); got.key != "" {
		t.Errorf("without attributes: %+v", got)
	}
	one := map[uint64]struct{}{1: {}}
	m := &metricWindow{values: map[attrID]map[uint64]struct{}{{"a", true}: one, {"c", false}: one, {"b", false}: one}}
	if got := m.top(); got != (attrID{"b", false}) {
		t.Errorf("a data point attribute comes first: %+v", got)
	}
}

func TestMergeKeepsTheNewestCause(t *testing.T) {
	now := time.Now()
	issue := func(cause string, seen time.Time) Report {
		return Report{Issues: []Issue{{Signal: "metrics", Rule: TooManySeries, Subject: "m", Cause: cause, LastSeen: seen}}}
	}
	r := Merge([]Report{issue("old", now.Add(-time.Minute)), issue("new", now)})
	if len(r.Issues) != 1 || r.Issues[0].Cause != "new" {
		t.Errorf("merged %+v", r.Issues)
	}
}

func BenchmarkCardinalityLimits(b *testing.B) {
	c := New()
	c.SetLimits(config.Limits{MaxMetricSeries: 1000, MaxAttributeValues: 1000})
	req := pointsFrom("shop", "m", 0, 100)
	b.ReportAllocs()
	for b.Loop() {
		runSized(c, req, 1)
	}
}

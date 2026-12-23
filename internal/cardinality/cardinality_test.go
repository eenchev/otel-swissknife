package cardinality

import (
	"strconv"
	"testing"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func feed(t *Tracker, msg proto.Message) {
	s := t.Begin()
	model.Walk(msg, s.Item)
	s.Done()
}

func TestExplodingAttribute(t *testing.T) {
	tr := New()
	// 50 points: user_id is unique per point, method has 2 values.
	for i := range 50 {
		req := testutil.Gauge("api", "http.requests", 1)
		dp := req.GetResourceMetrics()[0].GetScopeMetrics()[0].GetMetrics()[0].GetGauge().GetDataPoints()[0]
		dp.Attributes = []*commonpb.KeyValue{
			testutil.Str("method", []string{"GET", "POST"}[i%2]),
			testutil.Str("user_id", strconv.Itoa(i)),
		}
		feed(tr, req)
	}
	feed(tr, testutil.Gauge("api", "queue.depth", 3))
	ov := tr.Overview()
	if len(ov.Metrics) != 2 || ov.Metrics[0].Name != "http.requests" || ov.Metrics[0].Series != 50 || ov.Metrics[1].Series != 3 {
		t.Fatalf("overview %+v", ov.Metrics)
	}
	d, ok := tr.Detail("http.requests")
	if !ok || len(d.Keys) != 3 {
		t.Fatalf("detail %+v", d)
	}
	if k := d.Keys[0]; k.Key != "user_id" || k.Distinct != 50 || len(k.Top) != topValues {
		t.Errorf("top key %+v", k)
	}
	if k := d.Keys[1]; k.Key != "method" || k.Distinct != 2 || k.Top[0].Points != 25 {
		t.Errorf("method %+v", k)
	}
	if k := d.Keys[2]; k.Key != "service.name" || !k.Resource || k.Distinct != 1 {
		t.Errorf("resource key %+v", k)
	}
	tr.Reset()
	if len(tr.Overview().Metrics) != 0 {
		t.Error("reset kept metrics")
	}
}

// The same attributes in another order are the same series.
func TestSeriesIgnoresOrder(t *testing.T) {
	tr := New()
	for _, attrs := range [][]*commonpb.KeyValue{
		{testutil.Str("a", "1"), testutil.Str("b", "2")},
		{testutil.Str("b", "2"), testutil.Str("a", "1")},
		{testutil.Str("a", "2"), testutil.Str("b", "1")},
	} {
		req := testutil.Gauge("api", "m", 1)
		req.GetResourceMetrics()[0].GetScopeMetrics()[0].GetMetrics()[0].GetGauge().GetDataPoints()[0].Attributes = attrs
		feed(tr, req)
	}
	if s := tr.Overview().Metrics[0].Series; s != 2 {
		t.Errorf("series %d, want 2", s)
	}
	if _, ok := tr.Detail("nope"); ok {
		t.Error("unknown metric found")
	}
}

func TestOtherSignalsIgnored(t *testing.T) {
	tr := New()
	feed(tr, testutil.Traces("api", testutil.Span(1, 1, 0, "x", 0, 1, false)))
	if len(tr.Overview().Metrics) != 0 {
		t.Error("spans tracked")
	}
}

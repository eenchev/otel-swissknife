package e2e

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/spanmetrics"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// The span-metrics preview of the traces tail: two server spans of one
// route and an error, with an extra dimension and a time window.
func TestSpanMetrics(t *testing.T) {
	proxy := start(t, "async")
	base := proxy.api.URL + "/api/v1/traces/spanmetrics"
	tail := tailOf(t, proxy.p.Captures, model.Traces)
	route := testutil.Str("http.route", "/cart")
	if _, err := exportTraces(t, proxy.grpcAddr, testutil.Traces("checkout",
		testutil.Span(1, 1, 0, "GET /cart", tracepb.Span_SPAN_KIND_SERVER, 3, false, route),
		testutil.Span(1, 2, 0, "GET /cart", tracepb.Span_SPAN_KIND_SERVER, 30, false, route),
		testutil.Span(1, 3, 0, "GET /cart", tracepb.Span_SPAN_KIND_SERVER, 300, true, route),
	)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "3 spans in the tail", func() bool { return tail.Info().Buffered == 3 })

	code, out := postJSON(t, base, map[string]any{
		"settings": map[string]any{
			"dimensions":         []map[string]any{{"name": "http.route"}},
			"exclude_dimensions": []string{"status.code"},
			"histogram":          map[string]any{"self_time": true},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("preview: %d %s", code, out)
	}
	var res spanmetrics.Result
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatal(err)
	}
	if res.Spans != 3 || res.SeriesCount != 1 || res.Calls != 3 || res.Errors != 1 || res.TimeSeries != 1 {
		t.Fatalf("result %+v", res)
	}
	if res.SelfTime == nil || res.SelfTime.SeriesCount != 1 || res.SelfTime.Series[0].Calls != 3 {
		t.Errorf("self time %+v", res.SelfTime)
	}
	s := res.Series[0]
	if *s.Values[0] != "checkout" || *s.Values[2] != "SPAN_KIND_SERVER" || *s.Values[4] != "/cart" || s.P50 <= 0 {
		t.Errorf("series %+v", s)
	}

	future := time.Now().Add(time.Hour)
	code, out = postJSON(t, base, map[string]any{"capture": "tail-traces", "from": future})
	if err := json.Unmarshal(out, &res); code != http.StatusOK || err != nil || res.Spans != 0 {
		t.Errorf("window: %d %s", code, out)
	}
	for _, tc := range []struct {
		body map[string]any
		code int
	}{
		{map[string]any{"capture": "nope"}, 404},
		{map[string]any{"capture": "tail-logs"}, 400},
		{map[string]any{"source": "disk"}, 400},
		{map[string]any{"from": future, "to": future}, 400},
		{map[string]any{"settings": map[string]any{"histogram": map[string]any{"unit": "us"}}}, 400},
		{map[string]any{"x": 1}, 400},
	} {
		if code, out := postJSON(t, base, tc.body); code != tc.code {
			t.Errorf("%v: %d %s", tc.body, code, out)
		}
	}
}

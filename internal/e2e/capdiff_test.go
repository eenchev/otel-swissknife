package e2e

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/capdiff"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// Two time windows of the metrics tail: the second window has more
// series of one metric, a new metric and a new service.
func TestCaptureDiff(t *testing.T) {
	proxy := start(t, "async")
	base := proxy.api.URL + "/api/v1/captures/diff"
	tail := tailOf(t, proxy.p.Captures, model.Metrics)
	exportMetrics(t, proxy.grpcAddr, testutil.Gauge("api", "requests", 3))
	eventually(t, "3 points in the tail", func() bool { return tail.Info().Buffered == 3 })
	time.Sleep(5 * time.Millisecond)
	mid := time.Now()
	exportMetrics(t, proxy.grpcAddr, testutil.Gauge("api", "requests", 7))
	exportMetrics(t, proxy.grpcAddr, testutil.Gauge("web", "errors", 1))
	eventually(t, "11 points in the tail", func() bool { return tail.Info().Buffered == 11 })

	code, out := postJSON(t, base, map[string]any{
		"signal": "metrics",
		"a":      map[string]any{"capture": "tail-metrics", "to": mid},
		"b":      map[string]any{"capture": "tail-metrics", "from": mid},
	})
	if code != http.StatusOK {
		t.Fatalf("diff: %d %s", code, out)
	}
	var res capdiff.Result
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatal(err)
	}
	if res.A.Items != 3 || res.B.Items != 8 || res.NameKind != "metric" {
		t.Fatalf("sides %+v %+v", res.A, res.B)
	}
	names := map[string]capdiff.Name{}
	for _, n := range res.Names {
		names[n.Name] = n
	}
	if n := names["requests"]; n.Change != capdiff.Changed || n.SeriesA != 3 || n.SeriesB != 7 || n.Delta != 4 {
		t.Errorf("requests %+v", n)
	}
	if names["errors"].Change != capdiff.New {
		t.Errorf("names %+v", res.Names)
	}
	found := false
	for _, a := range res.Attributes {
		if a.Level == capdiff.LevelResource && a.Key == "service.name" {
			found = a.Change == capdiff.Changed && a.DistinctA == 1 && a.DistinctB == 2
		}
	}
	if !found {
		t.Errorf("attributes %+v", res.Attributes)
	}

	for _, tc := range []struct {
		body map[string]any
		code int
	}{
		{map[string]any{"a": map[string]any{"capture": "nope"}, "b": map[string]any{"capture": "tail-metrics"}}, 404},
		{map[string]any{"a": map[string]any{"capture": "tail-metrics"}, "b": map[string]any{"capture": "nope"}}, 404},
		{map[string]any{"a": map[string]any{"capture": "tail-metrics"}, "b": map[string]any{}}, 400},
		{map[string]any{"a": map[string]any{"capture": "tail-metrics"}, "b": map[string]any{"capture": "tail-logs"}}, 400},
		{map[string]any{
			"signal": "logs",
			"a":      map[string]any{"capture": "tail-metrics"}, "b": map[string]any{"capture": "tail-metrics"},
		}, 400},
		{map[string]any{
			"a": map[string]any{"capture": "tail-metrics", "from": mid, "to": mid},
			"b": map[string]any{"capture": "tail-metrics"},
		}, 400},
		{map[string]any{
			"a": map[string]any{"capture": "tail-metrics", "source": "disk"}, "b": map[string]any{"capture": "tail-metrics"},
		}, 400},
		{map[string]any{"x": 1}, 400},
	} {
		if code, out := postJSON(t, base, tc.body); code != tc.code {
			t.Errorf("%v: %d %s", tc.body, code, out)
		}
	}
}

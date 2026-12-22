package selftel

import (
	"strings"
	"testing"
	"time"
)

func TestHistogramOutput(t *testing.T) {
	fams := []*Family{{
		Name: "x_seconds", Help: "h",
		Hists: []HistSample{{Labels: []string{"destination", "a"}, Bounds: []float64{0.1, 1}, Counts: []uint64{1, 2, 1}, Sum: 3.5, Count: 4}},
	}}
	var b strings.Builder
	WritePrometheus(&b, fams)
	for _, want := range []string{
		"# TYPE x_seconds histogram", `x_seconds_bucket{destination="a",le="0.1"} 1`,
		`x_seconds_bucket{destination="a",le="1"} 3`, `x_seconds_bucket{destination="a",le="+Inf"} 4`,
		`x_seconds_sum{destination="a"} 3.5`, `x_seconds_count{destination="a"} 4`,
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q in\n%s", want, b.String())
		}
	}
	req := ToOTLP(fams, time.Unix(1, 0), time.Unix(2, 0), "v", nil)
	h := req.GetResourceMetrics()[0].GetScopeMetrics()[0].GetMetrics()[0].GetHistogram()
	dp := h.GetDataPoints()[0]
	if dp.GetCount() != 4 || dp.GetSum() != 3.5 || len(dp.GetBucketCounts()) != 3 || dp.GetAttributes()[0].GetKey() != "destination" {
		t.Errorf("otlp %v", h)
	}
}

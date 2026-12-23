package forwarder

import (
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
)

func TestMerge(t *testing.T) {
	old, now := time.Unix(1, 0), time.Unix(2, 0)
	c := config.Destination{Name: "a"}
	hist := func(seconds ...float64) *DestHistograms {
		h := newDestHists()
		for _, v := range seconds {
			h.latency.observe(v)
		}
		return h.snapshot()
	}
	first := hist(0.001)
	got := Merge(
		[]Status{
			{
				Config: c, SentRequests: 1, AvgLatencyMs: 10, Health: healthOK, LastError: "old", LastErrorAt: &old, LastOKAt: &now,
				Backends: []string{"x"}, Histograms: first,
			},
			{Config: config.Destination{Name: "b"}, Health: healthDisabled},
		},
		[]Status{{
			Config: c, SentRequests: 3, FailedReqs: 2, AvgLatencyMs: 30, Health: healthFailing, LastError: "new",
			LastErrorAt: &now, LastOKAt: &old, Backends: []string{"x", "y"}, Faults: &FaultCounts{Errors: 1},
			Histograms: hist(0.02, 0.02),
		}},
		[]Status{{Config: c, Health: healthIdle, Faults: &FaultCounts{Errors: 2, Partials: 1}}},
	)
	if len(got) != 2 || got[1].Config.Name != "b" {
		t.Fatalf("%+v", got)
	}
	a := got[0]
	if a.SentRequests != 4 || a.FailedReqs != 2 || a.AvgLatencyMs != 25 || a.Health != healthFailing ||
		a.LastError != "new" || a.LastOKAt != &now || len(a.Backends) != 2 ||
		*a.Faults != (FaultCounts{Errors: 3, Partials: 1}) {
		t.Errorf("%+v", a)
	}
	if l := a.Histograms.Latency; l.Count != 3 || l.Sum != 0.041 || l.P95 <= 0.01 || l.P95 > 0.025 ||
		a.Histograms.Payload.Count != 0 || first.Latency.Count != 1 {
		t.Errorf("histograms %+v, the first one %+v", a.Histograms, first)
	}
}

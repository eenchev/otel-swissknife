package forwarder

import (
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
)

func TestMerge(t *testing.T) {
	old, now := time.Unix(1, 0), time.Unix(2, 0)
	c := config.Destination{Name: "a"}
	got := Merge(
		[]Status{
			{
				Config: c, SentRequests: 1, AvgLatencyMs: 10, Health: healthOK, LastError: "old", LastErrorAt: &old, LastOKAt: &now,
				Backends: []string{"x"}, Histograms: &DestHistograms{},
			},
			{Config: config.Destination{Name: "b"}, Health: healthDisabled},
		},
		[]Status{{
			Config: c, SentRequests: 3, FailedReqs: 2, AvgLatencyMs: 30, Health: healthFailing, LastError: "new",
			LastErrorAt: &now, LastOKAt: &old, Backends: []string{"x", "y"}, Faults: &FaultCounts{Errors: 1},
		}},
		[]Status{{Config: c, Health: healthIdle, Faults: &FaultCounts{Errors: 2, Partials: 1}}},
	)
	if len(got) != 2 || got[1].Config.Name != "b" {
		t.Fatalf("%+v", got)
	}
	a := got[0]
	if a.SentRequests != 4 || a.FailedReqs != 2 || a.AvgLatencyMs != 25 || a.Health != healthFailing ||
		a.LastError != "new" || a.LastOKAt != &now || len(a.Backends) != 2 || a.Histograms != nil ||
		*a.Faults != (FaultCounts{Errors: 3, Partials: 1}) {
		t.Errorf("%+v", a)
	}
}

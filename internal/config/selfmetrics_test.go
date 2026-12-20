package config

import "testing"

func TestSelfMetricsValidate(t *testing.T) {
	for _, tc := range []struct {
		groups map[string]bool
		ok     bool
	}{
		{nil, true},
		{map[string]bool{"runtime": false, "core": true}, true},
		{map[string]bool{"core": false}, false},
		{map[string]bool{"nope": true}, false},
	} {
		if err := (SelfMetrics{Groups: tc.groups}).Validate(); (err == nil) != tc.ok {
			t.Errorf("%v: err %v", tc.groups, err)
		}
	}
}

func TestSelfMetricsEnabled(t *testing.T) {
	s := SelfMetrics{Groups: map[string]bool{"runtime": false, "destination_histograms": true}}
	got := s.Resolved()
	if got["runtime"] || !got["destination_histograms"] || !got[GroupCore] || !got["pii"] {
		t.Errorf("resolved %v", got)
	}
	if len(got) != len(MetricGroups) {
		t.Errorf("%d groups, want %d", len(got), len(MetricGroups))
	}
	if s.Enabled("nope") {
		t.Error("an unknown group is on")
	}
	if (SelfMetrics{}).Enabled("destination_histograms") {
		t.Error("destination_histograms is on by default")
	}
}

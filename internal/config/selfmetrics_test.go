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

// The old destination_stats.export still loads, as the group.
func TestOldExportKey(t *testing.T) {
	var c Config
	if err := decodeStrict([]byte("destination_stats:\n  histograms: true\n  export: true\n"), &c); err != nil {
		t.Fatal(err)
	}
	if !c.SelfMetrics.Enabled("destination_histograms") || c.DestinationStats.Export {
		t.Errorf("config %+v", c)
	}
	c = Config{}
	raw := "destination_stats:\n  export: true\nself_metrics:\n  groups:\n    destination_histograms: false\n"
	if err := decodeStrict([]byte(raw), &c); err != nil {
		t.Fatal(err)
	}
	if c.SelfMetrics.Enabled("destination_histograms") {
		t.Error("the old key won over the group")
	}
}

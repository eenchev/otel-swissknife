package config

import (
	"slices"
	"testing"
)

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

// Each role has core, only known groups in the order of MetricGroups, and
// each group is in a role.
func TestRoleGroups(t *testing.T) {
	used := map[string]bool{}
	for _, role := range []string{RoleStandalone, RoleMain, RoleIngestor, RoleAnalyzer} {
		groups := GroupsOf(role)
		if len(groups) == 0 || groups[0] != GroupCore {
			t.Errorf("%s: groups %v", role, groups)
		}
		last := -1
		for _, g := range groups {
			i := slices.IndexFunc(MetricGroups, func(m MetricGroup) bool { return m.Name == g })
			if i <= last {
				t.Errorf("%s: group %s unknown or out of order", role, g)
			}
			last, used[g] = i, true
		}
	}
	for _, g := range MetricGroups {
		if !used[g.Name] {
			t.Errorf("group %s is in no role", g.Name)
		}
	}
}

package selftel

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/checks"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/findstore"
)

func TestFindingFamilies(t *testing.T) {
	if FindingFamilies(nil, time.Now()) != nil {
		t.Fatal("no families without the committed findings")
	}
	now := time.Now()
	f := FindingFamilies([]findstore.Partition{
		{State: findstore.StateOK, Committed: now.Add(-10 * time.Second)},
		{State: findstore.StateStale, Committed: now.Add(-5 * time.Minute)},
		{State: findstore.StateMissing, Committed: now.Add(-time.Hour)},
	}, now)
	if len(f) != 2 || len(f[0].Samples) != 5 {
		t.Fatalf("families %+v", f)
	}
	for _, s := range f[0].Samples {
		want := map[string]float64{"ok": 1, "stale": 1, "missing": 1}[s.Labels[1]]
		if s.Value != want {
			t.Errorf("%v = %v, want %v", s.Labels, s.Value, want)
		}
	}
	if age := f[1].Samples[0].Value; age < 299 || age > 301 {
		t.Errorf("oldest age %v, want 300 (a missing partition does not count)", age)
	}
}

func TestCardinalityFamily(t *testing.T) {
	now := time.Now()
	issue := func(rule, subject, cause string, size int, age time.Duration) checks.Issue {
		return checks.Issue{Rule: rule, Subject: subject, Cause: cause, Max: size, LastSeen: now.Add(-age)}
	}
	issues := []checks.Issue{
		issue(checks.TooManySeries, "http.requests", "user_id", 501, 0),
		issue(checks.TooManyValues, "user_id", "", 101, time.Minute),
		issue(checks.TooManyValues, "user_id", "", 301, time.Minute), // the same labels: another limit
		issue(checks.TooManySeries, "gone", "id", 900, 2*time.Hour),
		issue(checks.TooManyLabels, "attributes", "", 40, 0),
	}
	f := CardinalityFamily(issues, now)
	want := []Sample{
		{Labels: []string{"rule", "too_many_series", "metric", "http.requests", "attribute", "user_id"}, Value: 501},
		{Labels: []string{"rule", "too_many_attribute_values", "metric", "", "attribute", "user_id"}, Value: 301},
	}
	if !reflect.DeepEqual(f.Samples, want) {
		t.Errorf("samples %+v", f.Samples)
	}
	issues = make([]checks.Issue, 0, 2*maxOverLimit)
	for i := range 2 * maxOverLimit {
		issues = append(issues, issue(checks.TooManySeries, fmt.Sprint("m", i), "id", 2, 0))
	}
	if n := len(CardinalityFamily(issues, now).Samples); n != maxOverLimit {
		t.Errorf("%d series", n)
	}
	off := Filter([]*Family{f}, config.RoleStandalone, config.SelfMetrics{})
	on := Filter([]*Family{f}, config.RoleMain, config.SelfMetrics{Groups: map[string]bool{"cardinality": true}})
	if len(off) != 0 || len(on) != 1 {
		t.Errorf("the group is opt-in: off %d, on %d", len(off), len(on))
	}
}

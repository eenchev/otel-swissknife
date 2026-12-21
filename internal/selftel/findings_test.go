package selftel

import (
	"testing"
	"time"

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

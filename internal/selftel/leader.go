package selftel

import (
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/leader"
)

// StandbyFamilies are all metrics of a standby Main: its own health and
// the election. The leader exports the rest.
func StandbyFamilies(version, revision string, s leader.Stats, c config.SelfMetrics) []*Family {
	out := []*Family{buildFamily(version, revision), RoleFamily(config.RoleMain)}
	out = append(append(out, LeaderFamilies(s)...), runtimeFamilies()...)
	return Filter(out, config.RoleMain, c)
}

// LeaderFamilies are the state of the leader election as one replica of
// Main sees it (docs/high-availability.md#metrics).
func LeaderFamilies(s leader.Stats) []*Family {
	leading := 0.0
	if s.Leading {
		leading = 1
	}
	out := make([]*Family, 0, 5)
	for _, f := range []struct {
		name, help string
		counter    bool
		v          float64
	}{
		{"leading", "1 while this replica of Main leads, 0 while it is a standby.", false, leading},
		{"epoch", "Number of the current leader: each new leader has a higher one.", false, float64(s.Epoch)},
		{
			"lease_age_seconds", "Time since the last good renewal of the lease, as this replica sees it.", false,
			s.Age.Seconds(),
		},
		{"changes_total", "New leaders after the first one that this replica saw.", true, float64(s.Changes)},
		{"errors_total", "Failed reads and writes of the lease in the shared storage.", true, float64(s.Failures)},
	} {
		fam := &Family{Name: "otel_swissknife_leader_" + f.name, Help: f.help, Counter: f.counter}
		fam.add(f.v)
		out = append(out, fam)
	}
	return out
}

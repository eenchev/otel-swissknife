package checks

import (
	"cmp"
	"time"

	"github.com/eenchev/otel-swissknife/internal/findings"
)

// Merge adds up the reports of more than one process.
func Merge(rs []Report) Report {
	out := Report{}
	lists := make([][]Issue, len(rs))
	for i, r := range rs {
		lists[i] = r.Issues
		out.Checked += r.Checked
		out.Overflow += r.Overflow
	}
	out.Issues = findings.Merge(lists,
		func(is *Issue) string {
			return string(is.Signal) + "\x00" + is.Rule + "\x00" + is.Where + "\x00" + is.Subject + "\x00" + is.Detail
		},
		func(d, s *Issue) {
			d.Count += s.Count
			d.Max = max(d.Max, s.Max)
			d.Services = findings.MergeServices(d.Services, s.Services)
			d.FirstSeen = earliest(d.FirstSeen, s.FirstSeen)
			if s.LastSeen.After(d.LastSeen) {
				d.LastSeen, d.Example, d.Cause = s.LastSeen, s.Example, s.Cause
			}
		},
		func(a, b Issue) int {
			return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Subject, b.Subject), cmp.Compare(a.Rule, b.Rule))
		})
	return out
}

func earliest(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

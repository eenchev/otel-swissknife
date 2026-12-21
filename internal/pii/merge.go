package pii

import (
	"cmp"

	"github.com/eenchev/otel-swissknife/internal/findings"
)

// Merge adds up the reports of more than one process.
func Merge(rs []Report) Report {
	out := Report{}
	lists := make([][]Finding, len(rs))
	for i, r := range rs {
		lists[i] = r.Findings
		out.Scanned += r.Scanned
		out.Overflow += r.Overflow
	}
	out.Findings = findings.Merge(lists,
		func(f *Finding) string { return string(f.Signal) + "\x00" + f.Kind + "\x00" + f.Where + "\x00" + f.Key },
		func(d, s *Finding) {
			d.Count += s.Count
			d.Services = findings.MergeServices(d.Services, s.Services)
			if s.FirstSeen.Before(d.FirstSeen) {
				d.FirstSeen = s.FirstSeen
			}
			if s.LastSeen.After(d.LastSeen) {
				d.LastSeen, d.Example = s.LastSeen, s.Example
			}
		},
		func(a, b Finding) int {
			return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Key, b.Key), cmp.Compare(a.Kind, b.Kind))
		})
	return out
}

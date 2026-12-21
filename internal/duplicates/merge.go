package duplicates

import (
	"cmp"

	"github.com/eenchev/otel-swissknife/internal/findings"
)

// Merge adds up the reports of more than one process. The settings are
// the ones of the first report.
func Merge(rs []Report) Report {
	out := Report{}
	lists := make([][]Source, len(rs))
	for i, r := range rs {
		if i == 0 {
			out.Settings = r.Settings
		}
		lists[i] = r.Sources
		out.Remembered += r.Remembered
		out.Forgotten += r.Forgotten
		out.Overflow += r.Overflow
	}
	out.Sources = findings.Merge(lists,
		func(s *Source) string { return string(s.Signal) + "\x00" + s.Service },
		func(d, s *Source) {
			d.Items += s.Items
			d.Duplicates += s.Duplicates
			d.SameRequest += s.SameRequest
			if s.LastSeen.After(d.LastSeen) {
				d.LastSeen, d.Example = s.LastSeen, s.Example
			}
		},
		func(a, b Source) int {
			return cmp.Or(cmp.Compare(b.Duplicates, a.Duplicates), cmp.Compare(a.Service, b.Service),
				cmp.Compare(a.Signal, b.Signal))
		})
	return out
}

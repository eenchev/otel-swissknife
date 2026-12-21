package clockskew

import (
	"cmp"

	"github.com/eenchev/otel-swissknife/internal/findings"
)

// Merge adds up the reports of more than one process. The average offset
// is weighted by the items. The settings are the ones of the first report.
func Merge(rs []Report) Report {
	out := Report{}
	lists := make([][]Source, len(rs))
	for i, r := range rs {
		if i == 0 {
			out.Settings = r.Settings
		}
		lists[i] = r.Sources
		out.NoTime += r.NoTime
		out.Overflow += r.Overflow
	}
	out.Sources = findings.Merge(lists,
		func(s *Source) string { return string(s.Signal) + "\x00" + s.Service },
		func(d, s *Source) {
			if n := d.Items + s.Items; n > 0 {
				d.AvgOffsetMs = int64((float64(d.AvgOffsetMs)*float64(d.Items) + float64(s.AvgOffsetMs)*float64(s.Items)) /
					float64(n))
			}
			d.Items += s.Items
			d.Ahead += s.Ahead
			d.Late += s.Late
			d.MinOffsetMs = min(d.MinOffsetMs, s.MinOffsetMs)
			d.MaxOffsetMs = max(d.MaxOffsetMs, s.MaxOffsetMs)
			d.Status = status(d)
			if s.LastSeen.After(d.LastSeen) {
				d.LastSeen, d.Example = s.LastSeen, s.Example
			}
		},
		func(a, b Source) int {
			return cmp.Or(cmp.Compare(b.Ahead+b.Late, a.Ahead+a.Late), cmp.Compare(a.Service, b.Service),
				cmp.Compare(a.Signal, b.Signal))
		})
	return out
}

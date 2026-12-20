package compare

import (
	"fmt"
	"slices"
	"strings"
)

// differences tells in short sentences how the answers of the
// destinations differ. Each sentence compares a destination with the
// first one.
func differences(ds []Dest) []string {
	out := []string{}
	if len(ds) < 2 {
		return out
	}
	base := ds[0]
	for _, d := range ds[1:] {
		if d.Accepted != base.Accepted {
			out = append(out, fmt.Sprintf("%s accepted %d items, %s accepted %d.",
				base.Name, base.Accepted, d.Name, d.Accepted))
		}
		if d.Failed != base.Failed {
			out = append(out, fmt.Sprintf("%s failed %d requests, %s failed %d.",
				base.Name, base.Failed, d.Name, d.Failed))
		}
		if bc, dc := values(base.Codes), values(d.Codes); !slices.Equal(bc, dc) {
			out = append(out, fmt.Sprintf("%s answered %s, %s answered %s.",
				base.Name, strings.Join(bc, ", "), d.Name, strings.Join(dc, ", ")))
		}
	}
	for _, d := range ds {
		for _, e := range d.Errors {
			if !inAll(ds, e.Value) {
				out = append(out, fmt.Sprintf("Only %s: %s (%s).", d.Name, e.Value, times(e.Count)))
			}
		}
	}
	if slow := slowest(ds); slow != "" {
		out = append(out, slow)
	}
	return out
}

// values are the sorted values of the counts.
func values(cs []Count) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Value
	}
	slices.Sort(out)
	return out
}

// inAll tells if every destination has the error message.
func inAll(ds []Dest, msg string) bool {
	for _, d := range ds {
		if !slices.ContainsFunc(d.Errors, func(c Count) bool { return c.Value == msg }) {
			return false
		}
	}
	return true
}

// slowest names the destination with the highest median latency when it
// is at least 2 times and 50 ms slower than the fastest one.
func slowest(ds []Dest) string {
	lo, hi := ds[0], ds[0]
	for _, d := range ds[1:] {
		if d.Latency.P50 < lo.Latency.P50 {
			lo = d
		}
		if d.Latency.P50 > hi.Latency.P50 {
			hi = d
		}
	}
	if hi.Latency.P50 < 2*lo.Latency.P50 || hi.Latency.P50-lo.Latency.P50 < 50 {
		return ""
	}
	return fmt.Sprintf("%s is slower: p50 %.0f ms, %s p50 %.0f ms.", hi.Name, hi.Latency.P50, lo.Name, lo.Latency.P50)
}

func times(n int) string {
	if n == 1 {
		return "1 time"
	}
	return fmt.Sprintf("%d times", n)
}

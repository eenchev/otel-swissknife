package pipemap

import (
	"cmp"
	"strconv"

	"github.com/eenchev/otel-swissknife/internal/findings"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// Merge adds up the reports of more than one process: the flows with the
// same sender and receiver become one flow.
func Merge(rs []Report) Report {
	out := Report{}
	lists := make([][]Flow, len(rs))
	for i, r := range rs {
		lists[i] = r.Flows
		out.Overflow += r.Overflow
	}
	out.Flows = findings.Merge(lists,
		func(f *Flow) string {
			return string(f.Signal) + "\x00" + f.Namespace + "\x00" + f.Service + "\x00" + f.SDK + "\x00" + f.Agent +
				"\x00" + f.Peer + "\x00" + f.Transport + "\x00" + strconv.FormatBool(f.NotForwarded)
		},
		func(d, s *Flow) {
			d.Items += s.Items
			d.Requests += s.Requests
			d.Rate += s.Rate
			d.Active = d.Active || s.Active
			if s.FirstSeen.Before(d.FirstSeen) {
				d.FirstSeen = s.FirstSeen
			}
			if s.LastSeen.After(d.LastSeen) {
				d.LastSeen = s.LastSeen
			}
		},
		func(a, b Flow) int {
			return cmp.Or(cmp.Compare(b.Items, a.Items), cmp.Compare(a.Service, b.Service),
				cmp.Compare(a.Signal, b.Signal), cmp.Compare(a.Transport, b.Transport))
		})
	return out
}

// Destination is a destination on the pipeline map: its name and
// counters, never its endpoint or headers.
type Destination struct {
	Name        string         `json:"name"`
	Protocol    string         `json:"protocol"`
	Signals     []model.Signal `json:"signals"`
	Disabled    bool           `json:"disabled"`
	Health      string         `json:"health"`
	SentItems   uint64         `json:"sent_items"`
	FailedItems uint64         `json:"failed_items"`
	Dropped     uint64         `json:"dropped_requests"`
	// Steps are the steps that the destination adds before it sends:
	// batching, fault_injection and load_balancing, in this order.
	Steps []string `json:"steps,omitempty"`
}

// healthRank orders the health states: a merged destination shows the
// worst one.
var healthRank = map[string]int{"disabled": 0, "idle": 1, "ok": 2, "failing": 3}

// MergeDestinations adds up the destinations with the same name over
// more than one process. The health is the worst one.
func MergeDestinations(lists [][]Destination) []Destination {
	return findings.Merge(lists, func(d *Destination) string { return d.Name },
		func(d, s *Destination) {
			d.SentItems += s.SentItems
			d.FailedItems += s.FailedItems
			d.Dropped += s.Dropped
			d.Disabled = d.Disabled && s.Disabled
			if healthRank[s.Health] > healthRank[d.Health] {
				d.Health = s.Health
			}
		},
		func(a, b Destination) int { return cmp.Compare(a.Name, b.Name) })
}

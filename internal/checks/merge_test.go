package checks

import (
	"testing"
	"time"
)

func TestMerge(t *testing.T) {
	t1, t2 := time.Unix(10, 0), time.Unix(20, 0)
	a := Report{Checked: 3, Overflow: 1, Issues: []Issue{
		{Signal: "traces", Rule: "r", Subject: "x", Count: 2, Max: 5, Services: []string{"a"}, FirstSeen: t1, LastSeen: t1, Example: "old"},
	}}
	b := Report{Checked: 4, Issues: []Issue{
		{Signal: "traces", Rule: "r", Subject: "x", Count: 3, Max: 2, Services: []string{"b"}, FirstSeen: t2, LastSeen: t2, Example: "new"},
		{Signal: "logs", Rule: "r", Subject: "y", Count: 1},
	}}
	m := Merge([]Report{a, b})
	if m.Checked != 7 || m.Overflow != 1 || len(m.Issues) != 2 {
		t.Fatalf("report: %+v", m)
	}
	is := m.Issues[0]
	if is.Count != 5 || is.Max != 5 || len(is.Services) != 2 || !is.FirstSeen.Equal(t1) || is.Example != "new" {
		t.Fatalf("issue: %+v", is)
	}
}

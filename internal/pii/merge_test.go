package pii

import (
	"testing"
	"time"
)

func TestMerge(t *testing.T) {
	t1, t2 := time.Unix(10, 0), time.Unix(20, 0)
	m := Merge([]Report{
		{Scanned: 2, Findings: []Finding{{Signal: "logs", Kind: "email", Key: "k", Count: 1, FirstSeen: t2, LastSeen: t2, Example: "b"}}},
		{Scanned: 3, Overflow: 2, Findings: []Finding{{Signal: "logs", Kind: "email", Key: "k", Count: 4, FirstSeen: t1, LastSeen: t1, Example: "a"}}},
	})
	if m.Scanned != 5 || m.Overflow != 2 || len(m.Findings) != 1 {
		t.Fatalf("report: %+v", m)
	}
	if f := m.Findings[0]; f.Count != 5 || !f.FirstSeen.Equal(t1) || !f.LastSeen.Equal(t2) || f.Example != "b" {
		t.Fatalf("finding: %+v", f)
	}
}

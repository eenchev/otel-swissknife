package clockskew

import "testing"

func TestMerge(t *testing.T) {
	m := Merge([]Report{
		{NoTime: 1, Sources: []Source{{Signal: "logs", Service: "a", Items: 1, AvgOffsetMs: 100, MinOffsetMs: 100, MaxOffsetMs: 100}}},
		{Sources: []Source{{Signal: "logs", Service: "a", Items: 3, Ahead: 1, AvgOffsetMs: -100, MinOffsetMs: -200, MaxOffsetMs: 0}}},
	})
	if m.NoTime != 1 || len(m.Sources) != 1 {
		t.Fatalf("report: %+v", m)
	}
	s := m.Sources[0]
	if s.Items != 4 || s.AvgOffsetMs != -50 || s.MinOffsetMs != -200 || s.MaxOffsetMs != 100 || s.Status != StatusAhead {
		t.Fatalf("source: %+v", s)
	}
}

package duplicates

import (
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
)

func TestMerge(t *testing.T) {
	set := config.Duplicates{MaxItems: 7}
	m := Merge([]Report{
		{Settings: set, Remembered: 2, Sources: []Source{{Signal: "traces", Service: "a", Items: 3, Duplicates: 1, LastSeen: time.Unix(1, 0)}}},
		{Forgotten: 1, Sources: []Source{
			{Signal: "traces", Service: "a", Items: 2, Duplicates: 2, SameRequest: 1, LastSeen: time.Unix(2, 0), Example: "x"},
		}},
	})
	if m.Settings.MaxItems != 7 || m.Remembered != 2 || m.Forgotten != 1 || len(m.Sources) != 1 {
		t.Fatalf("report: %+v", m)
	}
	if s := m.Sources[0]; s.Items != 5 || s.Duplicates != 3 || s.SameRequest != 1 || s.Example != "x" {
		t.Fatalf("source: %+v", s)
	}
}

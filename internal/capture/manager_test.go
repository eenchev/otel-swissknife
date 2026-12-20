package capture

import (
	"testing"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// No capture can take the id of a live tail, of any signal.
func TestCreateRefusesTailIDs(t *testing.T) {
	m := NewManager(10, "")
	for _, sig := range model.AllSignals {
		for _, other := range model.AllSignals {
			if _, err := m.Create(Definition{ID: TailID(sig), Signal: other}); err == nil {
				t.Errorf("capture %s for %s was created", TailID(sig), other)
			}
		}
		s, err := m.Session(TailID(sig))
		if err != nil || !s.Info().Tail || s.Info().Signal != sig {
			t.Errorf("tail of %s: %+v, %v", sig, s, err)
		}
	}
}

// An id is a folder of the capture store: no path parts, no leading dot.
func TestCreateRefusesPathIDs(t *testing.T) {
	m := NewManager(10, "")
	for _, id := range []string{".", "..", ".hidden", "a/b", `a\b`, "a b"} {
		if _, err := m.Create(Definition{ID: id, Signal: model.Traces}); err == nil {
			t.Errorf("capture %q was created", id)
		}
	}
	if _, err := m.Create(Definition{ID: "rec.v2-a_1", Signal: model.Traces}); err != nil {
		t.Error(err)
	}
}

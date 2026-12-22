package pipemap

import (
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
)

func TestSteps(t *testing.T) {
	m := New()
	m.CountStep(model.Traces, StepFilter, "f", 3, 2, base)
	m.CountStep(model.Traces, StepFilter, "f", 1, 0, base.Add(time.Second))
	m.CountStep(model.Logs, StepFilter, "f", 9, 0, base)
	m.CountStep(model.Logs, StepFilter, "none", 0, 0, base) // no items: not counted
	steps := func(sig model.Signal) []Step {
		return m.WithCounts(Pipeline{Signal: sig, Steps: []Step{{Type: StepFilter, Name: "f"}, {Type: StepTransform, Name: "f"}}}).Steps
	}
	if s := steps(model.Traces); s[0].Kept != 4 || s[0].Dropped != 2 || !s[0].LastSeen.Equal(base.Add(time.Second)) || s[1].Kept != 0 {
		t.Errorf("traces %+v", s)
	}
	m.Reset(model.Traces)
	if steps(model.Traces)[0].Kept != 0 || steps(model.Logs)[0].Kept != 9 {
		t.Error("the reset of one signal")
	}
	m.Reset("")
	if steps(model.Logs)[0].Kept != 0 {
		t.Error("the reset of all signals")
	}
}

func TestMergePipelines(t *testing.T) {
	head := Step{Type: StepHeadSampling, Name: "50%", Kept: 1, Dropped: 1}
	tail := Step{Type: StepTailSampling, Waiting: 2}
	a := []Pipeline{{Signal: model.Traces, Steps: []Step{head, tail}}}
	head.LastSeen = base
	b := []Pipeline{{Signal: model.Traces, Steps: []Step{{Type: StepFilter, Name: "f"}, head, tail}}, {Signal: model.Logs}}
	got := MergePipelines([][]Pipeline{a, b})
	if len(got) != 2 || len(got[0].Steps) != 3 {
		t.Fatalf("merged %+v", got)
	}
	s := got[0].Steps
	if s[0].Name != "f" || s[1].Kept != 2 || s[1].Dropped != 2 || !s[1].LastSeen.Equal(base) || s[2].Waiting != 4 {
		t.Errorf("steps %+v", s)
	}
	if a[0].Steps[0].Kept != 1 {
		t.Error("the merge changed its input")
	}
}

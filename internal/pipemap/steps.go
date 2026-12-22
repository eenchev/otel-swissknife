package pipemap

import (
	"cmp"
	"slices"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// The types of a Step. The first two are the types of a processor.
const (
	StepTransform    = "transform"
	StepFilter       = "filter"
	StepHeadSampling = "head_sampling"
	StepTailSampling = "tail_sampling"
)

// Step is one step that the items of a signal go through between the
// receivers and the destinations. An item that goes in is kept, dropped,
// or (tail sampling) waits for its decision.
type Step struct {
	Type string `json:"type"` // transform, filter, head_sampling or tail_sampling
	// Name is the name of a processor, or the percentage of the head
	// sampling.
	Name    string `json:"name,omitempty"`
	Kept    uint64 `json:"kept_items"`
	Dropped uint64 `json:"dropped_items"`
	// Waiting is the number of traces that wait for a tail decision.
	Waiting  int       `json:"waiting_traces,omitempty"`
	LastSeen time.Time `json:"last_seen,omitzero"`
}

// Pipeline is the steps of one signal, in the order in which they run.
type Pipeline struct {
	Signal model.Signal `json:"signal"`
	Steps  []Step       `json:"steps"`
}

type stepKey struct {
	signal    model.Signal
	typ, name string
}

// steps counts the items of the steps. It has its own lock: the
// forwarding path counts here, and must not wait for a report of the flows.
type steps struct {
	mu   sync.Mutex
	rows map[stepKey]Step
}

// CountStep counts the items that a step kept and dropped.
func (m *Map) CountStep(sig model.Signal, typ, name string, kept, dropped int, now time.Time) {
	if kept+dropped == 0 {
		return
	}
	k := stepKey{sig, typ, name}
	m.steps.mu.Lock()
	defer m.steps.mu.Unlock()
	s := m.steps.rows[k]
	s.Kept += uint64(max(kept, 0))
	s.Dropped += uint64(max(dropped, 0))
	s.LastSeen = now
	m.steps.rows[k] = s
}

// WithCounts puts the counts since the last reset in the steps of p.
func (m *Map) WithCounts(p Pipeline) Pipeline {
	m.steps.mu.Lock()
	defer m.steps.mu.Unlock()
	for i := range p.Steps {
		s := &p.Steps[i]
		c := m.steps.rows[stepKey{p.Signal, s.Type, s.Name}]
		s.Kept, s.Dropped, s.LastSeen = c.Kept, c.Dropped, c.LastSeen
	}
	return p
}

func (s *steps) reset(sig model.Signal) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.rows {
		if sig == "" || k.signal == sig {
			delete(s.rows, k)
		}
	}
}

// stepRank keeps the order of the stages when Main merges ingestors with
// different steps: the processors, then the head and the tail sampling.
var stepRank = map[string]int{StepHeadSampling: 1, StepTailSampling: 2}

// MergePipelines adds up the pipelines of more than one process: the
// steps with the same type and name become one step.
func MergePipelines(lists [][]Pipeline) []Pipeline {
	out := []Pipeline{}
	for _, l := range lists {
		for _, p := range l {
			i := slices.IndexFunc(out, func(o Pipeline) bool { return o.Signal == p.Signal })
			if i < 0 {
				out = append(out, Pipeline{Signal: p.Signal, Steps: slices.Clone(p.Steps)})
				continue
			}
			out[i].Steps = mergeSteps(out[i].Steps, p.Steps)
		}
	}
	return out
}

func mergeSteps(dst, src []Step) []Step {
	for _, s := range src {
		i := slices.IndexFunc(dst, func(d Step) bool { return d.Type == s.Type && d.Name == s.Name })
		if i < 0 {
			dst = append(dst, s)
			continue
		}
		d := &dst[i]
		d.Kept += s.Kept
		d.Dropped += s.Dropped
		d.Waiting += s.Waiting
		if s.LastSeen.After(d.LastSeen) {
			d.LastSeen = s.LastSeen
		}
	}
	slices.SortStableFunc(dst, func(a, b Step) int { return cmp.Compare(stepRank[a.Type], stepRank[b.Type]) })
	return dst
}

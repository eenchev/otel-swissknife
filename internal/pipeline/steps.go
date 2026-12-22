package pipeline

import (
	"strconv"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipemap"
	"github.com/eenchev/otel-swissknife/internal/sampling"
)

// countSteps counts on the map what the processors kept and dropped:
// counts are the items into each step, then the items that are left.
func (p *Pipeline) countSteps(sig model.Signal, steps []config.Processor, counts []int) {
	now := time.Now()
	for i, s := range steps {
		p.Map.CountStep(sig, s.Type, s.Name, counts[i+1], counts[i]-counts[i+1], now)
	}
}

// samplingCount counts on the map what the stages of a sampler decide.
func (p *Pipeline) samplingCount(cfg config.Sampling) sampling.Decided {
	name := headName(cfg)
	return func(head bool, kept, dropped int) {
		if head {
			p.Map.CountStep(model.Traces, pipemap.StepHeadSampling, name, kept, dropped, time.Now())
		} else {
			p.Map.CountStep(model.Traces, pipemap.StepTailSampling, "", kept, dropped, time.Now())
		}
	}
}

// headName is the name of the head sampling step: its percentage. A new
// percentage thus starts new counts.
func headName(cfg config.Sampling) string {
	if cfg.Head == nil {
		return ""
	}
	return strconv.FormatFloat(cfg.Head.SamplingPercentage, 'f', -1, 64) + "%"
}

// Steps are the steps between the receivers and the destinations for sig,
// or for each signal when sig is "", with their counts.
func (p *Pipeline) Steps(sig model.Signal) []pipemap.Pipeline {
	out := []pipemap.Pipeline{}
	for _, s := range model.AllSignals {
		if sig != "" && s != sig {
			continue
		}
		pl := pipemap.Pipeline{Signal: s, Steps: []pipemap.Step{}}
		for _, c := range p.Processors().Steps(s) {
			pl.Steps = append(pl.Steps, pipemap.Step{Type: c.Type, Name: c.Name})
		}
		if sm := p.Sampler(); s == model.Traces && sm.Active() {
			pl.Steps = append(pl.Steps, samplingSteps(sm)...)
		}
		out = append(out, p.Map.WithCounts(pl))
	}
	return out
}

func samplingSteps(s *sampling.Sampler) []pipemap.Step {
	var out []pipemap.Step
	cfg := s.Config()
	if cfg.Head != nil {
		out = append(out, pipemap.Step{Type: pipemap.StepHeadSampling, Name: headName(cfg)})
	}
	if cfg.Tail != nil {
		out = append(out, pipemap.Step{Type: pipemap.StepTailSampling, Waiting: s.Stats().TailBuffered})
	}
	return out
}

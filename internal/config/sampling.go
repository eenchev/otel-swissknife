package config

import (
	"errors"
	"fmt"
	"time"
)

// Sampling drops part of the traces before the proxy forwards them.
// Stats and captures still see all data. Both stages are off by default.
type Sampling struct {
	// Head keeps a percentage of the traces, by trace ID.
	Head *HeadSampling `yaml:"head,omitempty" json:"head,omitempty"`
	// Tail holds the spans of each trace for DecisionWait, then keeps the
	// trace when the Collector tail_sampling policies keep it.
	Tail *TailSampling `yaml:"tail,omitempty" json:"tail,omitempty"`
}

// HeadSampling is the trace-consistent probabilistic sampler.
type HeadSampling struct {
	SamplingPercentage float64 `yaml:"sampling_percentage" json:"sampling_percentage"`
	HashSalt           string  `yaml:"hash_salt,omitempty" json:"hash_salt,omitempty"`
}

// TailSampling holds the tail_sampling settings, with the Collector's keys.
type TailSampling struct {
	DecisionWait Duration `yaml:"decision_wait,omitempty" json:"decision_wait,omitempty"`
	NumTraces    int      `yaml:"num_traces,omitempty" json:"num_traces,omitempty"`
	// Policies are Collector tail_sampling policies. The sampling package
	// reads them; the config only keeps them.
	Policies []map[string]any `yaml:"policies" json:"policies"`
}

// percentage tells if p is 0 to 100; NaN (.nan in YAML) is not.
func percentage(p float64) bool { return p >= 0 && p <= 100 }

// Validate applies defaults and checks the ranges. The sampling package
// checks the policies.
func (s *Sampling) Validate() error {
	if h := s.Head; h != nil && !percentage(h.SamplingPercentage) {
		return fmt.Errorf("sampling.head.sampling_percentage must be 0 to 100, got %v", h.SamplingPercentage)
	}
	t := s.Tail
	if t == nil {
		return nil
	}
	orDefault(&t.DecisionWait, Duration(10*time.Second))
	orDefault(&t.NumTraces, 50000)
	if len(t.Policies) == 0 {
		return errors.New("sampling.tail needs at least one policy")
	}
	return nil
}

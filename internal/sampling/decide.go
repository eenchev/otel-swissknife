package sampling

import (
	"fmt"
	"slices"

	"github.com/eenchev/otel-swissknife/internal/config"
)

// Decider decides whole traces as the live sampler does, but at once: it
// has no decision wait, thus each trace must be complete. The pipeline
// simulation uses it.
type Decider struct {
	cfg  config.Sampling
	head func([]byte) bool
	tail []*Policy
}

// NewDecider compiles the sampling settings.
func NewDecider(cfg config.Sampling) (*Decider, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	d := &Decider{cfg: cfg}
	if h := cfg.Head; h != nil {
		d.head = headSampler(h.SamplingPercentage, h.HashSalt)
	}
	if t := cfg.Tail; t != nil {
		ps, err := TailPolicies(t.Policies)
		if err != nil {
			return nil, err
		}
		d.tail = ps
	}
	return d, nil
}

// Active is true when a stage is on.
func (d *Decider) Active() bool { return d != nil && (d.head != nil || d.tail != nil) }

// Decide keeps or drops one trace. The reason names the stage and, for the
// tail stage, the policy that decided.
func (d *Decider) Decide(t *Trace) (keep bool, reason string) {
	if d.head != nil && !d.head(t.ID) {
		return false, fmt.Sprintf("head sampling (%g%%) dropped the trace", d.cfg.Head.SamplingPercentage)
	}
	if d.tail == nil {
		return true, "head sampling kept the trace"
	}
	ds := make([]Decision, len(d.tail))
	for i, p := range d.tail {
		ds[i] = p.Evaluate(t)
	}
	keep = Final(ds)
	return keep, tailReason(d.tail, ds, keep)
}

func tailReason(ps []*Policy, ds []Decision, keep bool) string {
	want := []Decision{Dropped, InvertNotSampled}
	if keep {
		want = []Decision{Sampled, InvertSampled}
	}
	for i, dec := range ds {
		if slices.Contains(want, dec) {
			verb := "dropped"
			if keep {
				verb = "kept"
			}
			return fmt.Sprintf("tail policy %q %s the trace", ps[i].Name, verb)
		}
	}
	return "no tail policy sampled the trace"
}

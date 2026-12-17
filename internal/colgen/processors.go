package colgen

import (
	"fmt"
	"slices"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// Step types and default contexts, as in internal/transform.
const (
	typeTransform = "transform"
	typeFilter    = "filter"
)

var defaultContext = map[string]string{"traces": "span", "metrics": "datapoint", "logs": "log"}

// statementKeys are the transform processor's key of each signal.
var statementKeys = map[string]string{
	"traces": "trace_statements", "metrics": "metric_statements", "logs": "log_statements",
}

// filterContexts are the filter processor's keys of the OTTL contexts it
// has.
var filterContexts = map[string]map[string]string{
	"traces":  {"span": "span", "spanevent": "spanevent"},
	"metrics": {"metric": "metric", "datapoint": "datapoint"},
	"logs":    {"log": "log_record"},
}

// processors maps the OTTL steps to transform and filter processors. The
// proxy counts OTTL errors and keeps the item: error_mode ignore.
func (g *gen) processors(steps []config.Processor) {
	for i, p := range steps {
		if p.Name == "" {
			p.Name = fmt.Sprintf("%s-%d", p.Type, i+1)
		}
		if p.Disabled {
			g.note("Processor step %q is disabled: the config does not include it.", p.Name)
			continue
		}
		if p.Context == "" {
			p.Context = defaultContext[p.Signal]
		}
		key, ok := statementKeys[p.Signal]
		if !ok {
			g.note("Processor step %q is for %s: the Collector has no OTTL processor for it.", p.Name, p.Signal)
			continue
		}
		id := p.Type + "/" + idName(p.Name)
		switch p.Type {
		case typeTransform:
			g.Processors[id] = map[string]any{"error_mode": "ignore", key: []any{map[string]any{
				"context": p.Context, "statements": p.Statements,
			}}}
		case typeFilter:
			fk, ok := filterContexts[p.Signal][p.Context]
			if !ok {
				g.note("Filter step %q uses the %s context: the filter processor has no such context.", p.Name, p.Context)
				continue
			}
			g.Processors[id] = map[string]any{"error_mode": "ignore", p.Signal: map[string]any{fk: p.Conditions}}
		default:
			g.note("Processor step %q has the unknown type %q.", p.Name, p.Type)
			continue
		}
		sig := model.Signal(p.Signal)
		g.procs[sig] = append(g.procs[sig], id)
	}
}

// sampling maps the head and tail sampling of forwarded traces.
func (g *gen) sampling(s config.Sampling) {
	if h := s.Head; h != nil {
		g.Processors["probabilistic_sampler"] = map[string]any{"sampling_percentage": h.SamplingPercentage}
		g.procs[model.Traces] = append(g.procs[model.Traces], "probabilistic_sampler")
		g.note("probabilistic_sampler keeps the same percentage of traces, but it hashes the trace ID in a " +
			"different way. Thus it can keep other traces than the proxy.")
	}
	if t := s.Tail; t != nil {
		m := map[string]any{"policies": t.Policies}
		if t.DecisionWait > 0 {
			m["decision_wait"] = t.DecisionWait.String()
		}
		if t.NumTraces > 0 {
			m["num_traces"] = t.NumTraces
		}
		g.Processors["tail_sampling"] = m
		g.procs[model.Traces] = append(g.procs[model.Traces], "tail_sampling")
	}
}

// batchKey identifies the batching of a destination; empty when it is off.
func batchKey(b *config.Batch) string {
	if !b.Active() {
		return ""
	}
	return fmt.Sprintf("%d/%d/%s", b.MaxItems, b.MaxBytes, b.Timeout)
}

func allSameBatch(ds []*config.Destination) bool {
	k := batchKey(ds[0].Batch)
	return !slices.ContainsFunc(ds, func(d *config.Destination) bool { return batchKey(d.Batch) != k })
}

// batch adds the batch processor of a destination and returns its id.
func (g *gen) batch(d *config.Destination) string {
	id := "batch/" + idName(d.Name)
	if _, ok := g.Processors[id]; ok {
		return id
	}
	m := map[string]any{}
	if d.Batch.MaxItems > 0 {
		m["send_batch_size"] = d.Batch.MaxItems
	}
	if d.Batch.Timeout > 0 {
		m["timeout"] = d.Batch.Timeout.String()
	}
	g.Processors[id] = m
	if d.Batch.MaxBytes > 0 {
		g.note("Destination %q limits batches to %s: the batch processor has no byte limit.", d.Name, d.Batch.MaxBytes)
	}
	return id
}

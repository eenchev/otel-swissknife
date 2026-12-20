package pipesim

import (
	"fmt"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/sampling"
	"github.com/eenchev/otel-swissknife/internal/transform"
)

// transforms runs the enabled steps one at a time, to tell which step
// removed or changed what.
func transforms(cfgs []config.Processor, reqs []Input) ([]Input, Stage, error) {
	st := Stage{Name: "transforms", In: count(reqs)}
	all, err := transform.Compile(cfgs)
	if err != nil {
		return nil, Stage{}, err
	}
	why := map[string]int{}
	for _, p := range all.Config() {
		if p.Disabled {
			continue
		}
		one, err := transform.Compile([]config.Processor{p})
		if err != nil {
			return nil, Stage{}, err
		}
		if reqs, err = applyStep(one, p, reqs, why); err != nil {
			return nil, Stage{}, fmt.Errorf("processor %q: %w", p.Name, err)
		}
	}
	st.Out, st.Reasons = count(reqs), reasons(why)
	return reqs, st, nil
}

func applyStep(ch *transform.Chain, p config.Processor, reqs []Input, why map[string]int) ([]Input, error) {
	out := reqs[:0:0]
	for _, r := range reqs {
		if string(r.Signal) != p.Signal {
			out = append(out, r)
			continue
		}
		before := model.CountItems(r.Msg)
		msg, _, err := ch.Apply(r.Signal, r.Msg, nil)
		if err != nil {
			return nil, err
		}
		after := 0
		if msg != nil {
			after = model.CountItems(msg)
		}
		if removed := before - after; removed > 0 {
			why[fmt.Sprintf("filter %q removed", p.Name)] += removed
		} else if p.Type == transform.Transform && !proto.Equal(msg, r.Msg) {
			why[fmt.Sprintf("transform %q changed", p.Name)] += after
		}
		if msg != nil {
			out = append(out, Input{Signal: r.Signal, Msg: msg, Received: r.Received})
		}
	}
	return out, nil
}

// sample runs head and tail sampling on whole traces: all spans of a
// trace in the input are decided together, as after the decision wait.
func sample(cfg config.Sampling, reqs []Input) ([]Input, Stage, error) {
	st := Stage{Name: "sampling", In: count(reqs)}
	d, err := sampling.NewDecider(cfg)
	if err != nil {
		return nil, Stage{}, err
	}
	why := map[string]int{}
	if !d.Active() {
		st.Out, st.Reasons = st.In, []Reason{}
		return reqs, st, nil
	}
	keep := decideTraces(d, reqs, why)
	out := reqs[:0:0]
	for _, r := range reqs {
		if r.Signal != model.Traces {
			out = append(out, r)
			continue
		}
		var kept []*model.View
		model.Walk(r.Msg, func(v *model.View) {
			if keep[v.TraceID()] {
				kept = append(kept, v)
			}
		})
		if len(kept) > 0 {
			out = append(out, Input{Signal: r.Signal, Msg: model.BuildRequest(model.Traces, kept), Received: r.Received})
		}
	}
	st.Out, st.Reasons = count(out), reasons(why)
	return out, st, nil
}

// decideTraces groups the spans by trace and decides each trace once.
func decideTraces(d *sampling.Decider, reqs []Input, why map[string]int) map[string]bool {
	var order []string
	spans := map[string][]*model.View{}
	for _, r := range reqs {
		if r.Signal != model.Traces {
			continue
		}
		model.Walk(r.Msg, func(v *model.View) {
			id := v.TraceID()
			if _, ok := spans[id]; !ok {
				order = append(order, id)
			}
			spans[id] = append(spans[id], v)
		})
	}
	keep := map[string]bool{}
	for _, id := range order {
		req, _ := model.BuildRequest(model.Traces, spans[id]).(*coltracepb.ExportTraceServiceRequest)
		k, reason := d.Decide(sampling.NewTrace(req))
		keep[id] = k
		why[reason] += len(spans[id])
	}
	return keep
}

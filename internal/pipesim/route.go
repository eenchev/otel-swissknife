package pipesim

import (
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/checks"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// route fans the requests out to the destinations and runs each
// destination's load balancing, batching and backend limits.
func route(p Pipeline, reqs []Input) (Stage, []Destination, []string, error) {
	st := Stage{Name: "routing", In: count(reqs)}
	why := map[string]int{}
	dests := make([]Destination, 0, len(p.Destinations))
	var notes []string
	taken := map[model.Signal]bool{}
	for _, raw := range p.Destinations {
		cfg, err := normalized(raw)
		if err != nil {
			return Stage{}, nil, nil, err
		}
		d, n := destination(cfg, p.Limits, reqs)
		dests = append(dests, d)
		notes = append(notes, n...)
		if !cfg.Disabled {
			for _, s := range cfg.Signals {
				taken[s] = true
			}
		}
		if d.Routed.Items > 0 {
			why[fmt.Sprintf("to %q", cfg.Name)] = d.Routed.Items
		}
	}
	var out []Input
	for _, r := range reqs {
		if taken[r.Signal] {
			out = append(out, r)
			continue
		}
		why[fmt.Sprintf("no enabled destination takes %s", r.Signal)] += model.CountItems(r.Msg)
	}
	if len(p.Destinations) == 0 {
		notes = append(notes, "no destinations: the proxy answers OK and sends nothing (implicit black hole)")
	}
	st.Out, st.Reasons = count(out), reasons(why)
	return st, dests, notes, nil
}

// normalized applies the defaults to a copy of the destination.
func normalized(d config.Destination) (config.Destination, error) {
	if d.Batch != nil {
		b := *d.Batch
		d.Batch = &b
	}
	if d.LoadBalance != nil {
		lb := *d.LoadBalance
		lb.Endpoints = slices.Clone(lb.Endpoints)
		d.LoadBalance = &lb
	}
	d.Signals = slices.Clone(d.Signals)
	err := d.Normalize()
	return d, err
}

func destination(cfg config.Destination, lim config.Limits, reqs []Input) (d Destination, notes []string) {
	d = Destination{Name: cfg.Name, Primary: cfg.Primary, Disabled: cfg.Disabled, Reasons: []Reason{}}
	for _, s := range cfg.Signals {
		d.Signals = append(d.Signals, string(s))
	}
	if cfg.Disabled {
		d.Reasons = append(d.Reasons, Reason{Reason: "disabled: gets nothing", Items: count(reqs).Items})
		return d, nil
	}
	var mine []Input
	skipped := map[string]int{}
	for _, r := range reqs {
		if slices.Contains(cfg.Signals, r.Signal) {
			mine = append(mine, r)
		} else {
			skipped[fmt.Sprintf("does not take %s", r.Signal)] += model.CountItems(r.Msg)
		}
	}
	d.Routed = count(mine)
	if cfg.LoadBalance != nil {
		var note string
		d.Backends, note = balance(cfg, mine)
		if note != "" {
			notes = append(notes, note)
		}
	}
	sent := batches(cfg.Batch, mine)
	d.Batching = cfg.Batch.Active()
	d.Sent = d.Routed
	d.Sent.Requests = len(sent)
	over := limits(lim, sent)
	for r, n := range over {
		d.OverLimit += n
		skipped["backend limit: "+r] += n
	}
	d.Reasons = reasons(skipped)
	if cfg.Type == config.TypeBlackhole {
		notes = append(notes, fmt.Sprintf("%q is a black hole: it answers OK and sends nothing", cfg.Name))
	}
	return d, notes
}

// balance splits the items over the backends as the destination's load
// balancer does. A DNS resolver is not resolved: the simulation uses no
// network.
func balance(cfg config.Destination, reqs []Input) (backends []Backend, note string) {
	lb := cfg.LoadBalance
	if len(lb.Endpoints) == 0 {
		return nil, fmt.Sprintf("%q resolves its backends by DNS (%s) at run time; the split is not simulated",
			cfg.Name, lb.DNS)
	}
	order := slices.Clone(lb.Endpoints)
	slices.Sort(order)
	items := map[string]int{}
	traces := map[string]map[string]bool{}
	add := func(e string, v *model.View) {
		items[e]++
		if v.Signal == model.Traces {
			if traces[e] == nil {
				traces[e] = map[string]bool{}
			}
			traces[e][v.TraceID()] = true
		}
	}
	for i, r := range reqs {
		model.Walk(r.Msg, func(v *model.View) {
			if lb.Routing == "round_robin" || len(order) == 1 {
				add(order[i%len(order)], v)
				return
			}
			add(forwarder.PickBackend(order, forwarder.RoutingKey(lb.Routing, v)), v)
		})
	}
	out := make([]Backend, 0, len(order))
	for _, e := range order {
		out = append(out, Backend{Endpoint: e, Items: items[e], Traces: len(traces[e])})
	}
	return out, ""
}

// sent is one request that a destination sends: a batch, or a request
// as it came in when batching is off.
type sent struct {
	sig   model.Signal
	reqs  []Input
	items int
	bytes int
}

// batches groups the requests as the batcher does: one open batch per
// signal, sent when the next request would go over max_items or
// max_bytes, or comes after the timeout. The receive times of the
// capture stand for the arrival times.
func batches(b *config.Batch, reqs []Input) []sent {
	var out []sent
	if !b.Active() {
		for _, r := range reqs {
			out = append(out, sent{sig: r.Signal, reqs: []Input{r}, items: model.CountItems(r.Msg), bytes: proto.Size(r.Msg)})
		}
		return out
	}
	open := map[model.Signal]*sent{}
	for _, r := range reqs {
		n, size := model.CountItems(r.Msg), proto.Size(r.Msg)
		ob := open[r.Signal]
		if ob != nil && (ob.items+n > b.MaxItems || ob.bytes+size > int(b.MaxBytes) ||
			r.Received.Sub(ob.reqs[0].Received) > b.Timeout.D()) {
			out = append(out, *ob)
			ob = nil
		}
		if ob == nil {
			ob = &sent{sig: r.Signal}
			open[r.Signal] = ob
		}
		ob.reqs, ob.items, ob.bytes = append(ob.reqs, r), ob.items+n, ob.bytes+size
		if ob.items >= b.MaxItems {
			out = append(out, *ob)
			delete(open, r.Signal)
		}
	}
	for _, s := range model.AllSignals {
		if ob := open[s]; ob != nil {
			out = append(out, *ob)
		}
	}
	return out
}

// limits counts the items that the backend limits would refuse, by rule.
// An item that breaks several rules counts once, for its first rule.
func limits(lim config.Limits, sends []sent) map[string]int {
	out := map[string]int{}
	if lim == (config.Limits{}) {
		return out
	}
	c := checks.New()
	c.SetLimits(lim)
	for _, s := range sends {
		if m := int(lim.MaxRequestSize); m > 0 && s.bytes > m {
			out[strings.ReplaceAll(checks.RequestTooLarge, "_", " ")] += s.items
			continue
		}
		for _, r := range s.reqs {
			sess := c.Begin(0)
			model.Walk(r.Msg, func(v *model.View) {
				before := c.LimitCounts()
				sess.Item(v)
				if rule := newHit(before, c.LimitCounts()); rule != "" {
					out[rule]++
				}
			})
		}
	}
	return out
}

func newHit(before, after map[string]uint64) string {
	for _, r := range checks.LimitRules {
		if after[r] > before[r] {
			return strings.ReplaceAll(r, "_", " ")
		}
	}
	return ""
}

package pipesim

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/checks"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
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
		d, n := destination(cfg, p, reqs)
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

func destination(cfg config.Destination, p Pipeline, reqs []Input) (d Destination, notes []string) {
	d = Destination{Name: cfg.Name, Primary: cfg.Primary, Disabled: bool(cfg.Disabled), Reasons: []Reason{}}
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
		d.Backends, note = balance(cfg, p.Resolve, mine)
		if note != "" {
			notes = append(notes, note)
		}
	}
	sent, del := deliver(cfg, mine)
	d.Batching, d.Delivery = cfg.Batch.Active(), del
	if note := redactedKeys(cfg, mine); d.Batching && note != "" {
		notes = append(notes, note)
	}
	d.Sent = sentCount(sent)
	deliveryReasons(del, skipped)
	over := limits(p.Limits, sent)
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
// balancer does. A DNS name uses its answer in resolve: the simulation
// does no lookup.
func balance(cfg config.Destination, resolve map[string][]string, reqs []Input) (backends []Backend, note string) {
	lb := cfg.LoadBalance
	eps := lb.Endpoints
	if lb.DNS != "" {
		eps = resolve[lb.DNS]
		if len(eps) == 0 {
			return nil, fmt.Sprintf("%q resolves its backends by DNS (%s) at run time, and the draft has no answer "+
				"for it; add the backends under resolve to simulate the split", cfg.Name, lb.DNS)
		}
		note = fmt.Sprintf("%q uses the %d backends of resolve for %s", cfg.Name, len(eps), lb.DNS)
	}
	order := slices.Clone(eps)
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
	return out, note
}

// sent is one request that a destination sends: a batch, or a request
// as it came in when batching is off.
type sent struct {
	sig    model.Signal
	reqs   []Input
	items  int
	bytes  int
	opened time.Time // when the batch opened
}

// batchKeys are the inbound headers that split the batches of a
// destination, as in the batcher: the forwarded headers and the resend
// marker.
func batchKeys(cfg config.Destination) []string {
	keys := make([]string, 0, len(cfg.ForwardHeaders)+1)
	for _, k := range cfg.ForwardHeaders {
		keys = append(keys, strings.ToLower(k))
	}
	keys = append(keys, forwarder.MarkerHeader)
	slices.Sort(keys)
	return slices.Compact(keys)
}

// batchKey is the batch of a request: its signal and the values of the
// keys.
func batchKey(r Input, keys []string) string {
	var b strings.Builder
	b.WriteString(string(r.Signal))
	for _, k := range keys {
		b.WriteString("\x00" + k + "=" + r.Headers[k])
	}
	return b.String()
}

// redactedKeys tells which forwarded headers the capture keeps redacted:
// their values cannot split the batches in the simulation.
func redactedKeys(cfg config.Destination, reqs []Input) string {
	var hidden []string
	for _, k := range batchKeys(cfg) {
		for _, r := range reqs {
			if r.Headers[k] == flow.RedactedValue {
				hidden = append(hidden, k)
				break
			}
		}
	}
	if len(hidden) == 0 {
		return ""
	}
	return fmt.Sprintf("%q forwards %s, which the capture keeps redacted: the simulation puts requests with "+
		"other values of it in one batch", cfg.Name, strings.Join(hidden, ", "))
}

// sentCount sizes the sends: requests after batching, items and traces.
func sentCount(sent []sent) Count {
	var reqs []Input
	for _, s := range sent {
		reqs = append(reqs, s.reqs...)
	}
	c := count(reqs)
	c.Requests = len(sent)
	return c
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
				before := c.LimitCounts(v.Signal)
				sess.Item(v)
				if rule := newHit(before, c.LimitCounts(v.Signal)); rule != "" {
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

// Package transform runs an ordered chain of OTTL transforms and filters,
// with the semantics of the Collector's transform and filter processors,
// on the requests the proxy forwards.
package transform

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
)

type step struct {
	cfg     config.Processor
	c       *counters
	traces  func(context.Context, ptrace.Traces)
	metrics func(context.Context, pmetric.Metrics)
	logs    func(context.Context, plog.Logs)
}

// Chain is a compiled, immutable list of steps. Its counters are live.
type Chain struct {
	cfgs  []config.Processor
	steps map[model.Signal][]*step
	all   []*step
}

// Compile checks and parses the steps. The error names the failing step.
func Compile(cfgs []config.Processor) (*Chain, error) {
	ch := &Chain{cfgs: slices.Clone(cfgs), steps: map[model.Signal][]*step{}}
	names := map[string]bool{}
	for i := range ch.cfgs {
		p := &ch.cfgs[i]
		if p.Name == "" {
			p.Name = fmt.Sprintf("%s-%d", p.Type, i+1)
		}
		if names[p.Name] {
			return nil, fmt.Errorf("processor %q: the name is used twice", p.Name)
		}
		names[p.Name] = true
		s, err := newStep(*p)
		if err != nil {
			return nil, fmt.Errorf("processor %q: %w", p.Name, err)
		}
		p.Context = s.cfg.Context
		ch.all = append(ch.all, s)
		if !p.Disabled {
			sig := model.Signal(p.Signal)
			ch.steps[sig] = append(ch.steps[sig], s)
		}
	}
	return ch, nil
}

func newStep(p config.Processor) (*step, error) {
	if _, err := model.ParseSignal(p.Signal); err != nil {
		return nil, err
	}
	if _, ok := Contexts[p.Signal]; !ok {
		return nil, fmt.Errorf("processors do not support %s", p.Signal)
	}
	if p.Context == "" {
		p.Context = Contexts[p.Signal][0]
	}
	switch {
	case p.Type == Transform && len(p.Statements) == 0:
		return nil, errors.New("a transform needs statements")
	case p.Type == Filter && len(p.Conditions) == 0:
		return nil, errors.New("a filter needs conditions")
	case p.Type != Transform && p.Type != Filter:
		return nil, fmt.Errorf("type must be %s or %s, got %q", Transform, Filter, p.Type)
	}
	s := &step{cfg: p, c: &counters{}}
	var err error
	switch model.Signal(p.Signal) {
	case model.Traces:
		s.traces, err = tracesStep(p, s.c)
	case model.Metrics:
		s.metrics, err = metricsStep(p, s.c)
	case model.Logs:
		s.logs, err = logsStep(p, s.c)
	case model.Profiles: // refused above: no OTTL contexts
	}
	return s, err
}

// Config returns the steps as configured (with defaults filled in).
func (ch *Chain) Config() []config.Processor {
	if ch == nil {
		return nil
	}
	return slices.Clone(ch.cfgs)
}

// Steps are the enabled steps of the signal, in order.
func (ch *Chain) Steps(sig model.Signal) []config.Processor {
	if ch == nil {
		return nil
	}
	out := make([]config.Processor, len(ch.steps[sig]))
	for i, s := range ch.steps[sig] {
		out[i] = s.cfg
	}
	return out
}

// Active reports whether any enabled step works on the signal.
func (ch *Chain) Active(sig model.Signal) bool { return ch != nil && len(ch.steps[sig]) > 0 }

// Apply runs the signal's enabled steps on an export request. raw is its
// protobuf encoding when the caller has it. It returns the result and its
// protobuf encoding; a result with no items left is nil.
func (ch *Chain) Apply(
	sig model.Signal, msg proto.Message, raw []byte,
) (out proto.Message, outRaw []byte, err error) {
	outRaw, counts, err := ch.ApplyRaw(sig, msg, raw)
	if err != nil || counts[len(counts)-1] == 0 {
		return nil, nil, err
	}
	res := model.NewRequest(sig)
	if err := proto.Unmarshal(outRaw, res); err != nil {
		return nil, nil, err
	}
	return res, outRaw, nil
}

// ApplyRaw is Apply without the decode of the result: it returns the
// protobuf encoding of the result and the item counts: the items that go
// into each enabled step of the signal (see Steps), then the items of the
// result.
func (ch *Chain) ApplyRaw(sig model.Signal, msg proto.Message, raw []byte) (outRaw []byte, counts []int, err error) {
	if raw == nil {
		if raw, err = proto.Marshal(msg); err != nil {
			return nil, nil, err
		}
	}
	return ch.run(context.Background(), sig, raw)
}

func (ch *Chain) run(ctx context.Context, sig model.Signal, raw []byte) (out []byte, counts []int, err error) {
	steps := ch.steps[sig]
	counts = make([]int, 0, len(steps)+1)
	switch sig {
	case model.Traces:
		td, err := (&ptrace.ProtoUnmarshaler{}).UnmarshalTraces(raw)
		if err != nil {
			return nil, nil, err
		}
		for _, s := range steps {
			counts = append(counts, td.SpanCount())
			s.traces(ctx, td)
			if s.cfg.Type == Filter {
				pruneTraces(td)
			}
		}
		b, err := (&ptrace.ProtoMarshaler{}).MarshalTraces(td)
		return b, append(counts, td.SpanCount()), err
	case model.Metrics:
		md, err := (&pmetric.ProtoUnmarshaler{}).UnmarshalMetrics(raw)
		if err != nil {
			return nil, nil, err
		}
		for _, s := range steps {
			counts = append(counts, md.DataPointCount())
			s.metrics(ctx, md)
			if s.cfg.Type == Filter {
				pruneMetrics(md)
			}
		}
		b, err := (&pmetric.ProtoMarshaler{}).MarshalMetrics(md)
		return b, append(counts, md.DataPointCount()), err
	default:
		ld, err := (&plog.ProtoUnmarshaler{}).UnmarshalLogs(raw)
		if err != nil {
			return nil, nil, err
		}
		for _, s := range steps {
			counts = append(counts, ld.LogRecordCount())
			s.logs(ctx, ld)
			if s.cfg.Type == Filter {
				pruneLogs(ld)
			}
		}
		b, err := (&plog.ProtoMarshaler{}).MarshalLogs(ld)
		return b, append(counts, ld.LogRecordCount()), err
	}
}

// StepStatus is a step with its live numbers: items it saw, items a
// filter dropped, and statement or condition errors.
type StepStatus struct {
	config.Processor
	Items     uint64 `json:"items"`
	Dropped   uint64 `json:"dropped"`
	Errors    uint64 `json:"errors"`
	LastError string `json:"last_error,omitempty"`
}

// Status lists every step, enabled or not, in order.
func (ch *Chain) Status() []StepStatus {
	if ch == nil {
		return []StepStatus{}
	}
	out := make([]StepStatus, 0, len(ch.all))
	for _, s := range ch.all {
		out = append(out, StepStatus{
			Processor: s.cfg, Items: s.c.items.Load(), Dropped: s.c.dropped.Load(),
			Errors: s.c.errors.Load(), LastError: s.c.lastError(),
		})
	}
	return out
}

// CheckExpr parses one statement (typ transform) or condition (typ
// filter) of signal in context; an empty context tries every context of
// the signal, as the Collector infers it from the paths.
func CheckExpr(typ, signal, ottlContext, expr string) error {
	p := config.Processor{Type: typ, Signal: signal, Context: ottlContext}
	if typ == Filter {
		p.Conditions = []string{expr}
	} else {
		p.Statements = []string{expr}
	}
	if ottlContext != "" {
		_, err := newStep(p)
		return short(err, expr)
	}
	var first error
	for _, c := range Contexts[signal] {
		p.Context = c
		_, err := newStep(p)
		if err == nil {
			return nil
		}
		if first == nil {
			first = err
		}
	}
	return short(first, expr)
}

// short removes the statement itself from a parse error, as the editor
// shows the error under the statement.
func short(err error, expr string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	for _, kind := range []string{"statement", "condition"} {
		msg = strings.TrimPrefix(msg, "unable to parse OTTL "+kind+" "+strconv.Quote(expr)+": ")
	}
	return errors.New(msg)
}

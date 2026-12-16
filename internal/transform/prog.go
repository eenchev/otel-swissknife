package transform

import (
	"context"
	"maps"
	"sync"
	"sync/atomic"

	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl/ottlfuncs"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
)

// Types of steps.
const (
	Transform = "transform"
	Filter    = "filter"
)

var settings = componenttest.NewNopTelemetrySettings()

// counters are a step's live numbers.
type counters struct {
	items, dropped, errors atomic.Uint64
	mu                     sync.Mutex
	lastErr                string
}

func (c *counters) fail(err error) {
	c.errors.Add(1)
	c.mu.Lock()
	c.lastErr = err.Error()
	c.mu.Unlock()
}

func (c *counters) lastError() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastErr
}

// prog is a step's parsed statements or conditions for one OTTL context.
type prog[K any] struct {
	stmts []*ottl.Statement[K]
	conds []*ottl.Condition[K]
	c     *counters
}

type newParser[K any] func(
	map[string]ottl.Factory[K], component.TelemetrySettings, ...ottl.Option[K],
) (ottl.Parser[K], error)

func compile[K any](np newParser[K], typ string, stmts, conds []string, c *counters) (*prog[K], error) {
	funcs := ottlfuncs.StandardFuncs[K]()
	maps.Copy(funcs, ottlfuncs.StandardConverters[K]())
	parser, err := np(funcs, settings)
	if err != nil {
		return nil, err
	}
	p := &prog[K]{c: c}
	if typ == Filter {
		p.conds, err = parser.ParseConditions(conds)
	} else {
		p.stmts, err = parser.ParseStatements(stmts)
	}
	return p, err
}

// eval runs the step on one item and says whether to drop it. Errors are
// counted and the item is kept, as with the Collector's error_mode ignore.
func (p *prog[K]) eval(ctx context.Context, tc K) (drop bool) {
	p.c.items.Add(1)
	for _, cond := range p.conds {
		ok, err := cond.Eval(ctx, tc)
		if err != nil {
			p.c.fail(err)
			continue
		}
		if ok {
			p.c.dropped.Add(1)
			return true
		}
	}
	for _, st := range p.stmts {
		if _, _, err := st.Execute(ctx, tc); err != nil {
			p.c.fail(err)
		}
	}
	return false
}

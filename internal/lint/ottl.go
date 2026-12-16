package lint

import (
	"go.yaml.in/yaml/v3"

	"github.com/eenchev/otel-swissknife/internal/transform"
)

var transformKeys = map[string]string{
	"trace_statements":  "traces",
	"metric_statements": "metrics",
	"log_statements":    "logs",
}

var errorModes = []string{"ignore", "silent", "propagate"}

func (l *linter) errorMode(cfg *yaml.Node) {
	if _, v := get(cfg, "error_mode"); v != nil && !contains(errorModes, v.Value) {
		l.diag(Error, v, "error_mode must be ignore, silent or propagate")
	}
}

// transform checks the statements of a transform processor: a flat list,
// or groups with a context.
func (l *linter) transform(cfg *yaml.Node) {
	l.errorMode(cfg)
	for _, p := range pairs(cfg) {
		sig, ok := transformKeys[p[0].Value]
		if !ok || p[1].Kind != yaml.SequenceNode {
			continue
		}
		for _, item := range p[1].Content {
			if item.Kind == yaml.ScalarNode {
				l.expr(transform.Transform, sig, "", item)
				continue
			}
			_, ctx := get(item, "context")
			c := ""
			if ctx != nil {
				c = ctx.Value
			}
			if _, conds := get(item, "conditions"); conds != nil {
				for _, n := range conds.Content {
					l.expr(transform.Filter, sig, c, n)
				}
			}
			if _, st := get(item, "statements"); st != nil {
				for _, n := range st.Content {
					l.expr(transform.Transform, sig, c, n)
				}
			}
		}
	}
}

// filterContexts maps the filter processor's keys to OTTL contexts.
var filterContexts = map[string]map[string]string{
	"traces":  {"span": "span", "spanevent": "spanevent"},
	"metrics": {"metric": "metric", "datapoint": "datapoint"},
	"logs":    {"log_record": "log"},
}

// filter checks the conditions of a filter processor, and flags its
// legacy include/exclude syntax.
func (l *linter) filter(cfg *yaml.Node) {
	l.errorMode(cfg)
	for _, p := range pairs(cfg) {
		key := p[0].Value
		if key == "spans" {
			l.diag(Warning, p[0], "the spans include/exclude syntax is deprecated: use traces.span OTTL conditions")
			continue
		}
		ctxs, ok := filterContexts[key]
		if !ok {
			continue
		}
		for _, q := range pairs(p[1]) {
			c, ok := ctxs[q[0].Value]
			switch {
			case q[0].Value == "include" || q[0].Value == "exclude":
				l.diag(Warning, q[0], "the include/exclude syntax is deprecated: use OTTL conditions")
			case ok && q[1].Kind == yaml.SequenceNode:
				for _, n := range q[1].Content {
					l.expr(transform.Filter, key, c, n)
				}
			}
		}
	}
}

func (l *linter) expr(typ, sig, ctx string, n *yaml.Node) {
	if n.Kind != yaml.ScalarNode {
		l.diag(Error, n, "an OTTL %s must be a string", map[string]string{transform.Filter: "condition"}[typ]+
			map[string]string{transform.Transform: "statement"}[typ])
		return
	}
	if err := transform.CheckExpr(typ, sig, ctx, n.Value); err != nil {
		l.diag(Error, n, "%s", err.Error())
	}
}

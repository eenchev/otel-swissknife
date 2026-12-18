package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/lint"
	"github.com/eenchev/otel-swissknife/internal/transform"
)

func lintRoutes(h route) {
	h("POST /api/v1/lint/collector", withBody[lintCollectorBody](do("Check a Collector config", lintCollector)))
	h("POST /api/v1/lint/ottl", withBody[lintOTTLBody](do("Check OTTL statements or conditions", lintOTTL)))
}

const maxLintSize = 1 << 20

var errTooLarge = errors.New("the input is too large")

func lintCollector(r *http.Request) (lintAnswer, error) {
	var req lintCollectorBody
	if err := decode(r, &req); err != nil {
		return lintAnswer{}, err
	}
	if len(req.Config) > maxLintSize {
		return lintAnswer{}, badRequest(errTooLarge)
	}
	ds := lint.Lint(req.Config)
	if ds == nil {
		ds = []lint.Diagnostic{}
	}
	return lintAnswer{Diagnostics: ds}, nil
}

// exprDiag is a finding for one statement or condition, by its index.
type exprDiag struct {
	Index    int    `json:"index"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

// lintOTTL checks each statement or condition of a draft step, as the
// Transforms editor shows them.
func lintOTTL(r *http.Request) (ottlLintAnswer, error) {
	var req lintOTTLBody
	if err := decode(r, &req); err != nil {
		return ottlLintAnswer{}, err
	}
	if len(req.Exprs) > 1000 {
		return ottlLintAnswer{}, badRequest(errTooLarge)
	}
	out := []exprDiag{}
	seen := map[string]int{}
	for i, e := range req.Exprs {
		if e == "" {
			continue
		}
		if err := transform.CheckExpr(req.Type, req.Signal, req.Context, e); err != nil {
			out = append(out, exprDiag{Index: i, Severity: lint.Error, Message: err.Error()})
		} else if msg := ottlWarning(req.Type, e, seen); msg != "" {
			out = append(out, exprDiag{Index: i, Severity: lint.Warning, Message: msg})
		}
		if _, ok := seen[e]; !ok {
			seen[e] = i
		}
	}
	return ottlLintAnswer{Diagnostics: out}, nil
}

// ottlWarning finds a likely mistake in a line that parses: a filter
// condition that drops every item, or a line that an earlier line repeats.
func ottlWarning(typ, e string, seen map[string]int) string {
	if typ == transform.Filter && e == "true" {
		return "this condition is always true: the step drops every item"
	}
	if j, ok := seen[e]; ok {
		return fmt.Sprintf("this line is the same as line %d", j+1)
	}
	return ""
}

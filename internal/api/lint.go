package api

import (
	"errors"
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/lint"
	"github.com/eenchev/otel-swissknife/internal/transform"
)

func lintRoutes(h func(string, func(*http.Request) (any, error))) {
	h("POST /api/v1/lint/collector", lintCollector)
	h("POST /api/v1/lint/ottl", lintOTTL)
}

const maxLintSize = 1 << 20

var errTooLarge = errors.New("the input is too large")

func lintCollector(r *http.Request) (any, error) {
	var req struct {
		Config string `json:"config"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if len(req.Config) > maxLintSize {
		return nil, badRequest(errTooLarge)
	}
	ds := lint.Lint(req.Config)
	if ds == nil {
		ds = []lint.Diagnostic{}
	}
	return map[string]any{"diagnostics": ds}, nil
}

// exprDiag is a finding for one statement or condition, by its index.
type exprDiag struct {
	Index    int    `json:"index"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

// lintOTTL checks each statement or condition of a draft step, as the
// Transforms editor shows them.
func lintOTTL(r *http.Request) (any, error) {
	var req struct {
		Type    string   `json:"type"`
		Signal  string   `json:"signal"`
		Context string   `json:"context"`
		Exprs   []string `json:"exprs"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if len(req.Exprs) > 1000 {
		return nil, badRequest(errTooLarge)
	}
	out := []exprDiag{}
	for i, e := range req.Exprs {
		if e == "" {
			continue
		}
		if err := transform.CheckExpr(req.Type, req.Signal, req.Context, e); err != nil {
			out = append(out, exprDiag{Index: i, Severity: lint.Error, Message: err.Error()})
		}
	}
	return map[string]any{"diagnostics": out}, nil
}

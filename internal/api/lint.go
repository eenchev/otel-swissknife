package api

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/eenchev/otel-swissknife/internal/lint"
	"github.com/eenchev/otel-swissknife/internal/transform"
)

func (s *Server) lintRoutes(h route) {
	h("GET /api/v1/lint/collector/targets", do("List the Collector releases a config can be checked for", s.lintTargets))
	h("POST /api/v1/lint/collector", withBody[lintCollectorBody](do("Check a Collector config", s.lintCollector)))
	h("POST /api/v1/lint/ottl", withBody[lintOTTLBody](do("Check OTTL statements or conditions", lintOTTL)))
}

const maxLintSize = 1 << 20

var errTooLarge = errors.New("the input is too large")

func (s *Server) lintCollector(r *http.Request) (lintAnswer, error) {
	var req lintCollectorBody
	if err := decode(r, &req); err != nil {
		return lintAnswer{}, err
	}
	if len(req.Config) > maxLintSize {
		return lintAnswer{}, badRequest(errTooLarge)
	}
	var t lint.Target
	if req.Target != nil {
		t = *req.Target
	}
	ds, err := lint.LintFor(req.Config, t)
	if err != nil {
		return lintAnswer{}, badRequest(err)
	}
	if req.Validate {
		more, err := s.validate(r, req.Config)
		if err != nil {
			return lintAnswer{}, err
		}
		ds = append(ds, more...)
		slices.SortStableFunc(ds, func(a, b lint.Diagnostic) int { return cmp.Compare(a.Line, b.Line) })
	}
	if ds == nil {
		ds = []lint.Diagnostic{}
	}
	return lintAnswer{Diagnostics: ds}, nil
}

// validate runs otelcol validate of the configured binary. It runs one
// at a time: each run starts a Collector process.
func (s *Server) validate(r *http.Request, config string) ([]lint.Diagnostic, error) {
	if s.Validator == nil {
		return nil, badRequest(errors.New("otelcol validate is off: start the proxy with -otelcol-validate PATH"))
	}
	if !s.validating.CompareAndSwap(false, true) {
		return nil, httpError{http.StatusConflict, "otelcol validate is running; try again when it ends"}
	}
	defer s.validating.Store(false)
	v := *s.Validator
	v.ExpandEnv = false // a config from a request never reads the host environment
	ds, err := v.Validate(r.Context(), config)
	if err != nil {
		return nil, httpError{http.StatusBadGateway, err.Error()}
	}
	return ds, nil
}

// lintTargets lists the distributions and releases in the catalog.
func (s *Server) lintTargets(*http.Request) (lintTargetsAnswer, error) {
	out := lintTargetsAnswer{Distributions: []lintDistribution{}, Validate: s.Validator != nil}
	if s.Validator != nil {
		out.Validator = &s.Validator.Info
	}
	for _, t := range lint.Distributions() {
		n := len(out.Distributions)
		if n == 0 || out.Distributions[n-1].Name != t.Distribution {
			out.Distributions = append(out.Distributions, lintDistribution{Name: t.Distribution})
			n++
		}
		out.Distributions[n-1].Versions = append(out.Distributions[n-1].Versions, t.Version)
	}
	return out, nil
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

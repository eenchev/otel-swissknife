package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/cardinality"
	"github.com/eenchev/otel-swissknife/internal/checks"
	"github.com/eenchev/otel-swissknife/internal/clockskew"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/duplicates"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pii"
)

// The live analysers (checks, PII, duplicates, clock skew, the pipeline
// map) have one shape: GET <path> gives the findings and DELETE <path>
// removes them. Both take an optional ?signal=; without it they cover all
// signals. An analyser with settings also has PUT <path>/settings.

// signalQuery reads the optional ?signal=; "" is all signals.
func signalQuery(r *http.Request) (model.Signal, error) {
	q := r.URL.Query().Get("signal")
	if q == "" {
		return "", nil
	}
	sig, err := model.ParseSignal(q)
	if err != nil {
		return "", badRequest(err)
	}
	return sig, nil
}

// findingRoutes adds GET and DELETE <path> for one analyser; what names
// its findings in the summaries. On Main, DELETE starts a new findings
// epoch of the detector, which only hides what Main shows.
func findingRoutes[R any](
	s *Server, h route, path, what string, report func(model.Signal) R, reset func(model.Signal),
) {
	detector := strings.TrimPrefix(path, "/api/v1/")
	h("GET "+path, do("Get "+what+" of one signal or of all", func(r *http.Request) (R, error) {
		sig, err := signalQuery(r)
		if err != nil {
			var zero R
			return zero, err
		}
		return report(sig), nil
	}).withQuery("signal"))
	h("DELETE "+path, do("Remove "+what+" of one signal or of all", func(r *http.Request) (okAnswer, error) {
		sig, err := signalQuery(r)
		if err != nil {
			return okAnswer{}, err
		}
		if s.Live != nil {
			if !slices.Contains(cluster.ResetDetectors, detector) {
				return okAnswer{}, httpError{http.StatusBadRequest, "main cannot remove " + what +
					": it shows what the ingestors keep in memory"}
			}
			return s.mainReset(r, func(actor string) error {
				return s.Live.ResetFindings(r.Context(), detector, sig, actor, time.Now())
			})
		}
		reset(sig)
		return okResult, nil
	}).withQuery("signal"))
}

// settingsRoute adds PUT <path> for the settings of an analyser: set
// checks and applies them, get returns them as they apply now. On Main it
// publishes the next version of the cluster-wide settings of the analyzers
// with field, as PUT /api/v1/cluster/analyzer-settings does.
func settingsRoute[C any](s *Server, h route, path, summary string, set func(C) error, get func() C,
	field func(*config.DesiredSettings, C),
) {
	onMain := func(r *http.Request) (C, error) {
		var c C
		if err := decode(r, &c); err != nil {
			var zero C
			return zero, err
		}
		return c, s.publishRole(r, s.analyzerSettings(), func(d *config.DesiredSettings) { field(d, c) })
	}
	local := func(r *http.Request) (C, error) {
		var c C
		if err := decode(r, &c); err != nil {
			var zero C
			return zero, err
		}
		if err := set(c); err != nil {
			var zero C
			return zero, badRequest(err)
		}
		return get(), nil
	}
	h("PUT "+path, withBody[C](do(summary, orDesired(s, onMain, autosaved(s, local)))))
}

// insightRoutes are the checks, backend limits, cardinality, clock-skew,
// duplicate and PII routes. The handlers read s.P at each request: the
// OpenAPI document is made without a pipeline.
func (s *Server) insightRoutes(h route) {
	findingRoutes(s, h, "/api/v1/checks", "the check findings",
		func(sig model.Signal) checks.Report {
			if s.Live != nil {
				return s.Live.Checks(context.Background(), sig)
			}
			return s.P.Checks.Report(sig)
		},
		func(sig model.Signal) { s.P.Checks.Reset(sig) })
	findingRoutes(s, h, "/api/v1/pii", "the PII findings",
		func(sig model.Signal) pii.Report {
			if s.Live != nil {
				return s.Live.PII(context.Background(), sig)
			}
			return s.P.PII.Report(sig)
		},
		func(sig model.Signal) { s.P.PII.Reset(sig) })
	findingRoutes(s, h, "/api/v1/duplicates", "the services that send duplicates",
		func(sig model.Signal) duplicates.Report {
			if s.Live != nil {
				return s.Live.Duplicates(context.Background(), sig)
			}
			return s.P.Dups.Report(sig)
		},
		func(sig model.Signal) { s.P.Dups.Reset(sig) })
	settingsRoute(s, h, "/api/v1/duplicates/settings", "Set the duplicate detector",
		func(c config.Duplicates) error { return s.P.SetDuplicates(c) },
		func() config.Duplicates { return s.P.Dups.Settings() },
		func(d *config.DesiredSettings, c config.Duplicates) { d.Duplicates = &c })
	findingRoutes(s, h, "/api/v1/clockskew", "the services with a clock skew",
		func(sig model.Signal) clockskew.Report {
			if s.Live != nil {
				return s.Live.ClockSkew(context.Background(), sig)
			}
			return s.P.Clock.Report(sig)
		},
		func(sig model.Signal) { s.P.Clock.Reset(sig) })
	settingsRoute(s, h, "/api/v1/clockskew/settings", "Set the clock-skew thresholds",
		func(c config.ClockSkew) error { return s.P.SetClockSkew(c) },
		func() config.ClockSkew { return s.P.Clock.Settings() },
		func(d *config.DesiredSettings, c config.ClockSkew) { d.ClockSkew = &c })
	h("GET /api/v1/limits", do("Get the backend limits", s.limits))
	settingsRoute(s, h, "/api/v1/limits", "Set the backend limits",
		func(l config.Limits) error { return s.P.SetLimits(l) }, func() config.Limits { return s.P.Limits() },
		func(d *config.DesiredSettings, l config.Limits) { d.Limits = &l })
	h("GET /api/v1/cardinality", do("List the metrics by series count",
		func(r *http.Request) (cardinality.Overview, error) {
			if s.Live != nil {
				return s.Live.Cardinality(r.Context()), nil
			}
			return s.P.Cardinality.Overview(), nil
		}))
	h("GET /api/v1/cardinality/metric",
		do("Get the attributes and top values of one metric", s.cardinalityMetric).withQuery("name"))
	h("DELETE /api/v1/cardinality", do("Remove the cardinality data", func(r *http.Request) (okAnswer, error) {
		if s.Live != nil {
			return s.mainReset(r, func(actor string) error {
				return s.Live.ResetFindings(r.Context(), "cardinality", "", actor, time.Now())
			})
		}
		s.P.Cardinality.Reset()
		return okResult, nil
	}))
}

// cardinalityMetric takes the metric in ?name=, as names may hold "/".
func (s *Server) cardinalityMetric(r *http.Request) (cardinality.Detail, error) {
	name := r.URL.Query().Get("name")
	var d cardinality.Detail
	var ok bool
	if s.Live != nil {
		d, ok = s.Live.Metric(r.Context(), name)
	} else {
		d, ok = s.P.Cardinality.Detail(name)
	}
	if !ok {
		return cardinality.Detail{}, httpError{http.StatusNotFound, fmt.Sprintf("metric %q not seen", name)}
	}
	return d, nil
}

// limits are the limits of the checks: on Main, the ones of the
// analyzers, which run the checks.
func (s *Server) limits(r *http.Request) (config.Limits, error) {
	if s.Live != nil {
		l, _ := s.Live.Limits(r.Context())
		return l, nil
	}
	return s.P.Limits(), nil
}

// mainReset runs a logical reset of Main for a settings editor
// (docs/cluster.md#reset-on-main).
func (s *Server) mainReset(r *http.Request, reset func(actor string) error) (okAnswer, error) {
	if err := s.mayChange(r, config.DesiredSettings{}); err != nil {
		return okAnswer{}, err
	}
	if err := reset(cluster.Actor(r.Context())); err != nil {
		return okAnswer{}, err
	}
	return okResult, nil
}

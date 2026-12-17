package api

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/spanmetrics"
)

// spanMetricsRequest previews the spanmetrics connector on captured spans.
type spanMetricsRequest struct {
	// Capture is a traces capture id; empty is the traces live tail.
	Capture string `json:"capture,omitempty"`
	// Source is memory (the default) or store.
	Source string `json:"source,omitempty"`
	// From and To limit the spans by capture time; zero is no limit.
	From     time.Time            `json:"from,omitzero"`
	To       time.Time            `json:"to,omitzero"`
	Settings spanmetrics.Settings `json:"settings"`
	// Limit is the maximum number of series rows (default 200).
	Limit int `json:"limit,omitempty"`
}

func (s *Server) spanMetricsRoutes(h route) {
	h("POST /api/v1/traces/spanmetrics", withBody[spanMetricsRequest](do(
		"Preview the RED metrics (calls, errors, duration) that the spanmetrics connector derives from captured spans",
		s.spanMetrics)))
}

func (s *Server) spanMetrics(r *http.Request) (*spanmetrics.Result, error) {
	var req spanMetricsRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Capture == "" {
		req.Capture = capture.TailID(model.Traces)
	}
	if !req.From.IsZero() && !req.To.IsZero() && !req.From.Before(req.To) {
		return nil, badRequest(errors.New("from must be before to"))
	}
	sig, recs, err := s.P.Captures.Items(req.Capture, req.Source, req.From, req.To)
	if err != nil {
		if errors.Is(err, capture.ErrNotFound) {
			return nil, err
		}
		return nil, badRequest(err)
	}
	if sig != model.Traces {
		return nil, badRequest(fmt.Errorf("capture %s has %s, not traces", req.Capture, sig))
	}
	spans := make([]spanmetrics.Span, len(recs))
	sampled := false
	for i, rec := range recs {
		spans[i] = toSpan(rec)
		sampled = sampled || (rec.SampleRatio > 0 && rec.SampleRatio < 1)
	}
	res, err := spanmetrics.Compute(spans, req.Settings, req.Limit)
	if err != nil {
		return nil, badRequest(err)
	}
	if sampled {
		res.Warnings = append(res.Warnings,
			"the capture samples spans: the counts are of the captured spans, the Collector sees more")
	}
	return res, nil
}

// toSpan reads the fields of a captured span.
func toSpan(rec *capture.Record) spanmetrics.Span {
	it := rec.Item
	status, _ := it["status"].(map[string]any)
	code, _ := status["code"].(string)
	name, _ := it["name"].(string)
	kind, _ := it["kind"].(string)
	dur, _ := it["duration_ms"].(float64)
	attrs, _ := it["attributes"].(map[string]any)
	return spanmetrics.Span{Name: name, Kind: kind, Status: code, DurationMs: dur, Attrs: attrs, Resource: rec.Resource}
}

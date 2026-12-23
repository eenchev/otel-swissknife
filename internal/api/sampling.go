package api

import (
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/sampling"
)

// maxSimulatedSpans caps the spans one simulation reads from a capture.
const maxSimulatedSpans = 50_000

type simulateBody struct {
	// Capture is the capture to read; empty means the traces live tail.
	Capture string `json:"capture"`
	// Policies is the YAML of a Collector config, a tail_sampling processor
	// or a list of policies.
	Policies string `json:"policies"`
	Limit    int    `json:"limit"`
	Only     string `json:"only"` // "", sampled or not_sampled
}

// simulateSampling runs tail_sampling policies on a capture's traces.
func (s *Server) simulateSampling(r *http.Request) (*sampling.Report, error) {
	var b simulateBody
	if err := decode(r, &b); err != nil {
		return nil, err
	}
	policies, err := sampling.Parse(b.Policies)
	if err != nil {
		return nil, badRequest(err)
	}
	if b.Capture == "" {
		b.Capture = capture.TailID(model.Traces)
	}
	sess, err := s.P.Captures.Session(b.Capture)
	if err != nil {
		return nil, err
	}
	var recs []*capture.Record
	page := sess.Find(capture.Query{Limit: 1000})
	for {
		recs = append(recs, page.Items...)
		if page.NextBefore == 0 || len(recs) >= maxSimulatedSpans {
			break
		}
		page = sess.Find(capture.Query{Limit: 1000, Before: page.NextBefore})
	}
	return sampling.Simulate(policies, recs, sampling.Options{Limit: b.Limit, Only: b.Only})
}

func (s *Server) getSampling(r *http.Request) (app.Sampling, error) {
	a, ok, err := fromIngestor[app.Sampling](s, r, app.PartSampling)
	if !ok {
		return s.Sampling()
	}
	if err != nil || r.URL.Query().Get("instance") != "" {
		return a, err
	}
	// The spans that all ingestors sampled.
	all, err := liveParts[app.Sampling](s, r, app.PartSampling)
	if err != nil {
		return a, err
	}
	a.Stats = &sampling.Stats{}
	for _, x := range all {
		if x.Stats != nil {
			a.Stats.Add(*x.Stats)
		}
	}
	return a, nil
}

// samplingOf is the sampling config of a body.
func samplingOf(b app.Sampling) (config.Sampling, error) {
	cfg := config.Sampling{Head: b.Head}
	if t := b.Tail; t != nil {
		ps, err := sampling.PolicyMaps(t.PoliciesYAML)
		if err != nil {
			return config.Sampling{}, badRequest(err)
		}
		cfg.Tail = &config.TailSampling{DecisionWait: t.DecisionWait, NumTraces: t.NumTraces, Policies: ps}
	}
	return cfg, nil
}

func (s *Server) updateSampling(r *http.Request) (app.Sampling, error) {
	var b app.Sampling
	if err := decode(r, &b); err != nil {
		return app.Sampling{}, err
	}
	cfg, err := samplingOf(b)
	if err != nil {
		return app.Sampling{}, err
	}
	if err := s.P.SetSampling(cfg); err != nil {
		return app.Sampling{}, badRequest(err)
	}
	return s.getSampling(r)
}

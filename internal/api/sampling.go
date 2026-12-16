package api

import (
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/capture"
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
func (s *Server) simulateSampling(r *http.Request) (any, error) {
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
		return nil, httpError{http.StatusNotFound, err.Error()}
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

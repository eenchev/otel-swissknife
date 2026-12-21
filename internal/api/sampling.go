package api

import (
	"net/http"

	"go.yaml.in/yaml/v3"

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

// samplingBody is the head and tail sampling of the forwarding path. The
// tail policies are YAML text, as in the Collector.
type samplingBody struct {
	Head *config.HeadSampling `json:"head"`
	Tail *tailBody            `json:"tail"`
	// Stats is only in answers.
	Stats *sampling.Stats `json:"stats,omitempty"`
}

type tailBody struct {
	DecisionWait config.Duration `json:"decision_wait"`
	NumTraces    int             `json:"num_traces"`
	PoliciesYAML string          `json:"policies_yaml"`
}

func (s *Server) getSampling(r *http.Request) (samplingBody, error) {
	if a, ok, err := fromIngestor[samplingBody](s, r, partSampling); ok {
		return a, err
	}
	smp := s.P.Sampler()
	b := samplingBody{}
	if smp == nil {
		return b, nil
	}
	cfg := smp.Config()
	st := smp.Stats()
	b.Head, b.Stats = cfg.Head, &st
	if t := cfg.Tail; t != nil {
		y, err := yaml.Marshal(map[string]any{"policies": t.Policies})
		if err != nil {
			return samplingBody{}, err
		}
		b.Tail = &tailBody{DecisionWait: t.DecisionWait, NumTraces: t.NumTraces, PoliciesYAML: string(y)}
	}
	return b, nil
}

// samplingOf is the sampling config of a body.
func samplingOf(b samplingBody) (config.Sampling, error) {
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

func (s *Server) updateSampling(r *http.Request) (samplingBody, error) {
	var b samplingBody
	if err := decode(r, &b); err != nil {
		return samplingBody{}, err
	}
	cfg, err := samplingOf(b)
	if err != nil {
		return samplingBody{}, err
	}
	if err := s.P.SetSampling(cfg); err != nil {
		return samplingBody{}, badRequest(err)
	}
	return s.getSampling(r)
}

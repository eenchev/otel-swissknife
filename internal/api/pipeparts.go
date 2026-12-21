package api

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/cluster"
)

// The pipeline of a distributed setup is the one of each ingestor: Main
// shows the pipeline of one ingestor (?instance=, default the first),
// read-only (docs/cluster.md#pipeline-on-main).

// The parts of the pipeline in the live record of an ingestor. The
// backend limits of the checks are with the destinations.
const (
	partReceivers    = "receivers"
	partProcessors   = "processors"
	partSampling     = "sampling"
	partDestinations = "destinations"
	partLimits       = "limits"
	partDraft        = "pipesim_draft"
	partLoads        = cluster.RunLoads
	partReplays      = cluster.RunReplays
)

// errPipelineOnMain refuses a change of the pipeline on Main.
var errPipelineOnMain = httpError{
	http.StatusBadRequest,
	"main shows the pipeline of the ingestors: change it in Cluster > Settings " +
		"(PUT /api/v1/cluster/settings) or in the ingestor config",
}

// PipelineParts are the GET answers of the pipeline, for the live record
// of an ingestor. They hold no secrets: the API redacts them.
func (s *Server) PipelineParts() map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "/", http.NoBody)
	add := func(k string, v any, err error) {
		if err != nil {
			return
		}
		if b, err := json.Marshal(v); err == nil {
			out[k] = b
		}
	}
	r, err := s.listReceivers(req)
	add(partReceivers, r, err)
	p, err := s.listProcessors(req)
	add(partProcessors, p, err)
	sm, err := s.getSampling(req)
	add(partSampling, sm, err)
	d, err := s.listDestinations(req)
	add(partDestinations, d, err)
	l, err := s.limits(req)
	add(partLimits, l, err)
	dr, err := s.pipesimDraft(req)
	add(partDraft, dr, err)
	if s.Loads != nil {
		add(partLoads, s.Loads.List(), nil)
	}
	if s.Replays != nil {
		add(partReplays, s.Replays.List(), nil)
	}
	return out
}

// fromIngestor reads part of the pipeline of an ingestor on Main; ok is
// false outside Main.
func fromIngestor[R any](s *Server, r *http.Request, part string) (out R, ok bool, err error) {
	if s.Live == nil {
		return out, false, nil
	}
	raw, err := s.Live.Pipeline(r.Context(), r.URL.Query().Get("instance"), part)
	if err != nil {
		return out, true, httpError{http.StatusNotFound, err.Error()}
	}
	err = json.Unmarshal(raw, &out)
	return out, true, err
}

// onIngestors refuses fn on Main: the pipeline is the one of the
// ingestors.
func onIngestors[A any](s *Server, fn func(*http.Request) (A, error)) func(*http.Request) (A, error) {
	return func(r *http.Request) (A, error) {
		if s.Live != nil {
			var zero A
			return zero, errPipelineOnMain
		}
		return fn(r)
	}
}

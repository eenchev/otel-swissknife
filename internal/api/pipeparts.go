package api

import (
	"encoding/json"
	"net/http"
)

// The pipeline of a distributed setup is the one of each ingestor: Main
// shows the pipeline of one ingestor (?instance=, default the first),
// read-only (docs/cluster.md#pipeline-on-main).

// errPipelineOnMain refuses a change of the pipeline on Main.
var errPipelineOnMain = httpError{
	http.StatusBadRequest,
	"main shows the pipeline of the ingestors: change it in Cluster > Settings " +
		"(PUT /api/v1/cluster/settings) or in the ingestor config",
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

// notOnMain refuses fn on Main with why: Main has no data for it.
func notOnMain[A any](s *Server, why string, fn func(*http.Request) (A, error)) func(*http.Request) (A, error) {
	return func(r *http.Request) (A, error) {
		if s.isMain() {
			var zero A
			return zero, httpError{http.StatusBadRequest, why}
		}
		return fn(r)
	}
}

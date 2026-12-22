package api

import (
	"encoding/json"
	"net/http"
)

// The pipeline of a distributed setup is the one of each ingestor: Main
// shows the pipeline of one ingestor (?instance=, default the first;
// docs/cluster.md#pipeline-on-main).

// fromIngestor reads part of the pipeline of an ingestor on Main; ok is
// false outside Main.
func fromIngestor[R any](s *Server, r *http.Request, part string) (out R, ok bool, err error) {
	if s.Live == nil {
		return out, false, nil
	}
	out, err = livePart[R](s, r, r.URL.Query().Get("instance"), part)
	return out, true, err
}

// livePart reads part of the live record of the ingestor id.
func livePart[R any](s *Server, r *http.Request, id, part string) (out R, err error) {
	raw, err := s.Live.Pipeline(r.Context(), id, part)
	if err != nil {
		return out, httpError{http.StatusNotFound, err.Error()}
	}
	err = json.Unmarshal(raw, &out)
	return out, err
}

// liveParts is part of the pipeline of each running ingestor.
func liveParts[R any](s *Server, r *http.Request, part string) ([]R, error) {
	raws, err := s.Live.Pipelines(r.Context(), part)
	if err != nil {
		return nil, err
	}
	out := make([]R, len(raws))
	for i, raw := range raws {
		if err := json.Unmarshal(raw, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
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

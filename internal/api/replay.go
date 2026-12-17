package api

import (
	"errors"
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/replay"
)

func (s *Server) replayRoutes(h func(string, func(*http.Request) (any, error))) {
	h("GET /api/v1/replays", s.listReplays)
	h("POST /api/v1/replays", s.startReplay)
	h("GET /api/v1/replays/{id}", s.getReplay)
	h("POST /api/v1/replays/{id}/stop", s.stopReplay)
	lintRoutes(h) // here to keep Handler short
	s.loadRoutes(h)
}

func (s *Server) replays() (*replay.Manager, error) {
	if s.Replays == nil {
		return nil, httpError{http.StatusNotFound, "replay is not enabled"}
	}
	return s.Replays, nil
}

func (s *Server) listReplays(*http.Request) (any, error) {
	m, err := s.replays()
	if err != nil {
		return nil, err
	}
	return map[string]any{"replays": m.List()}, nil
}

func (s *Server) startReplay(r *http.Request) (any, error) {
	m, err := s.replays()
	if err != nil {
		return nil, err
	}
	var spec replay.Spec
	if err := decode(r, &spec); err != nil {
		return nil, err
	}
	st, err := m.Start(spec)
	if errors.Is(err, capture.ErrNotFound) {
		return nil, httpError{http.StatusNotFound, err.Error()}
	}
	if err != nil {
		return nil, badRequest(err)
	}
	return st, nil
}

func (s *Server) getReplay(r *http.Request) (any, error) {
	m, err := s.replays()
	if err != nil {
		return nil, err
	}
	st, err := m.Get(r.PathValue("id"))
	if errors.Is(err, replay.ErrNotFound) {
		return nil, httpError{http.StatusNotFound, err.Error()}
	}
	return st, err
}

func (s *Server) stopReplay(r *http.Request) (any, error) {
	m, err := s.replays()
	if err != nil {
		return nil, err
	}
	if err := m.Stop(r.PathValue("id")); err != nil {
		return nil, httpError{http.StatusNotFound, err.Error()}
	}
	return m.Get(r.PathValue("id"))
}

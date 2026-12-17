package api

import (
	"errors"
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/replay"
)

func (s *Server) replayRoutes(h route) {
	h("GET /api/v1/replays", do("List the replays", s.listReplays))
	h("POST /api/v1/replays", withBody[replay.Spec](do("Start a replay of a capture", s.startReplay)))
	h("GET /api/v1/replays/{id}", do("Get a replay", s.getReplay))
	h("POST /api/v1/replays/{id}/stop", do("Stop a replay", s.stopReplay))
}

func (s *Server) replays() (*replay.Manager, error) {
	if s.Replays == nil {
		return nil, httpError{http.StatusNotFound, "replay is not enabled"}
	}
	return s.Replays, nil
}

func (s *Server) listReplays(*http.Request) (replaysAnswer, error) {
	m, err := s.replays()
	if err != nil {
		return replaysAnswer{}, err
	}
	return replaysAnswer{Replays: m.List()}, nil
}

func (s *Server) startReplay(r *http.Request) (replay.Status, error) {
	m, err := s.replays()
	if err != nil {
		return replay.Status{}, err
	}
	var spec replay.Spec
	if err := decode(r, &spec); err != nil {
		return replay.Status{}, err
	}
	st, err := m.Start(spec)
	if errors.Is(err, capture.ErrNotFound) {
		return replay.Status{}, httpError{http.StatusNotFound, err.Error()}
	}
	if err != nil {
		return replay.Status{}, badRequest(err)
	}
	return st, nil
}

func (s *Server) getReplay(r *http.Request) (replay.Status, error) {
	m, err := s.replays()
	if err != nil {
		return replay.Status{}, err
	}
	st, err := m.Get(r.PathValue("id"))
	if errors.Is(err, replay.ErrNotFound) {
		return replay.Status{}, httpError{http.StatusNotFound, err.Error()}
	}
	return st, err
}

func (s *Server) stopReplay(r *http.Request) (replay.Status, error) {
	m, err := s.replays()
	if err != nil {
		return replay.Status{}, err
	}
	if err := m.Stop(r.PathValue("id")); err != nil {
		return replay.Status{}, httpError{http.StatusNotFound, err.Error()}
	}
	return m.Get(r.PathValue("id"))
}

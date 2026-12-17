package api

import (
	"errors"
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/loadgen"
)

func (s *Server) loadRoutes(h func(string, func(*http.Request) (any, error))) {
	h("GET /api/v1/loads", s.listLoads)
	h("POST /api/v1/loads", s.startLoad)
	h("GET /api/v1/loads/{id}", s.getLoad)
	h("POST /api/v1/loads/{id}/stop", s.stopLoad)
}

func (s *Server) loads() (*loadgen.Manager, error) {
	if s.Loads == nil {
		return nil, httpError{http.StatusNotFound, "the load generator is not enabled"}
	}
	return s.Loads, nil
}

func (s *Server) listLoads(*http.Request) (any, error) {
	m, err := s.loads()
	if err != nil {
		return nil, err
	}
	return map[string]any{"loads": m.List()}, nil
}

func (s *Server) startLoad(r *http.Request) (any, error) {
	m, err := s.loads()
	if err != nil {
		return nil, err
	}
	var spec loadgen.Spec
	if err := decode(r, &spec); err != nil {
		return nil, err
	}
	st, err := m.Start(spec)
	if err != nil {
		return nil, badRequest(err)
	}
	return st, nil
}

func (s *Server) getLoad(r *http.Request) (any, error) {
	m, err := s.loads()
	if err != nil {
		return nil, err
	}
	st, err := m.Get(r.PathValue("id"))
	if errors.Is(err, loadgen.ErrNotFound) {
		return nil, httpError{http.StatusNotFound, err.Error()}
	}
	return st, err
}

func (s *Server) stopLoad(r *http.Request) (any, error) {
	m, err := s.loads()
	if err != nil {
		return nil, err
	}
	if err := m.Stop(r.PathValue("id")); err != nil {
		return nil, httpError{http.StatusNotFound, err.Error()}
	}
	return m.Get(r.PathValue("id"))
}

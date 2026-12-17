package api

import (
	"errors"
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/loadgen"
)

func (s *Server) loadRoutes(h route) {
	h("GET /api/v1/loads", do("List the load-generator runs", s.listLoads))
	h("POST /api/v1/loads", withBody[loadgen.Spec](do("Start a load-generator run", s.startLoad)))
	h("GET /api/v1/loads/{id}", do("Get a load-generator run", s.getLoad))
	h("POST /api/v1/loads/{id}/stop", do("Stop a load-generator run", s.stopLoad))
}

func (s *Server) loads() (*loadgen.Manager, error) {
	if s.Loads == nil {
		return nil, httpError{http.StatusNotFound, "the load generator is not enabled"}
	}
	return s.Loads, nil
}

func (s *Server) listLoads(*http.Request) (loadsAnswer, error) {
	m, err := s.loads()
	if err != nil {
		return loadsAnswer{}, err
	}
	return loadsAnswer{Loads: m.List()}, nil
}

func (s *Server) startLoad(r *http.Request) (loadgen.Status, error) {
	m, err := s.loads()
	if err != nil {
		return loadgen.Status{}, err
	}
	var spec loadgen.Spec
	if err := decode(r, &spec); err != nil {
		return loadgen.Status{}, err
	}
	st, err := m.Start(spec)
	if err != nil {
		return loadgen.Status{}, badRequest(err)
	}
	return st, nil
}

func (s *Server) getLoad(r *http.Request) (loadgen.Status, error) {
	m, err := s.loads()
	if err != nil {
		return loadgen.Status{}, err
	}
	st, err := m.Get(r.PathValue("id"))
	if errors.Is(err, loadgen.ErrNotFound) {
		return loadgen.Status{}, httpError{http.StatusNotFound, err.Error()}
	}
	return st, err
}

func (s *Server) stopLoad(r *http.Request) (loadgen.Status, error) {
	m, err := s.loads()
	if err != nil {
		return loadgen.Status{}, err
	}
	if err := m.Stop(r.PathValue("id")); err != nil {
		return loadgen.Status{}, httpError{http.StatusNotFound, err.Error()}
	}
	return m.Get(r.PathValue("id"))
}

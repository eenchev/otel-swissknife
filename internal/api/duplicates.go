package api

import (
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/duplicates"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// duplicateRoutes are the routes of the duplicate detector.
func (s *Server) duplicateRoutes(h route) {
	h("GET /api/v1/duplicates", do("Get the services that send duplicates", s.duplicates).withQuery("signal"))
	h("DELETE /api/v1/duplicates", do("Remove the duplicate findings", s.resetDuplicates))
	h("PUT /api/v1/duplicates/settings", withBody[config.Duplicates](
		do("Set the duplicate detector", autosaved(s, s.updateDuplicates))))
}

// duplicates takes an optional ?signal=.
func (s *Server) duplicates(r *http.Request) (duplicates.Report, error) {
	var sig model.Signal
	if q := r.URL.Query().Get("signal"); q != "" {
		var err error
		if sig, err = model.ParseSignal(q); err != nil {
			return duplicates.Report{}, badRequest(err)
		}
	}
	return s.P.Dups.Report(sig), nil
}

func (s *Server) resetDuplicates(*http.Request) (okAnswer, error) {
	s.P.Dups.Reset()
	return okResult, nil
}

func (s *Server) updateDuplicates(r *http.Request) (config.Duplicates, error) {
	var c config.Duplicates
	if err := decode(r, &c); err != nil {
		return config.Duplicates{}, err
	}
	if err := s.P.Dups.SetSettings(c); err != nil {
		return config.Duplicates{}, badRequest(err)
	}
	return s.P.Dups.Settings(), nil
}

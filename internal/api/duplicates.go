package api

import (
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// duplicateRoutes are the routes of the duplicate detector.
func (s *Server) duplicateRoutes(h func(string, func(*http.Request) (any, error))) {
	h("GET /api/v1/duplicates", s.duplicates)
	h("DELETE /api/v1/duplicates", s.resetDuplicates)
	h("PUT /api/v1/duplicates/settings", s.autosaved(s.updateDuplicates))
}

// duplicates takes an optional ?signal=.
func (s *Server) duplicates(r *http.Request) (any, error) {
	var sig model.Signal
	if q := r.URL.Query().Get("signal"); q != "" {
		var err error
		if sig, err = model.ParseSignal(q); err != nil {
			return nil, badRequest(err)
		}
	}
	return s.P.Dups.Report(sig), nil
}

func (s *Server) resetDuplicates(*http.Request) (any, error) {
	s.P.Dups.Reset()
	return map[string]bool{"ok": true}, nil
}

func (s *Server) updateDuplicates(r *http.Request) (any, error) {
	var c config.Duplicates
	if err := decode(r, &c); err != nil {
		return nil, err
	}
	if err := s.P.Dups.SetSettings(c); err != nil {
		return nil, badRequest(err)
	}
	return s.P.Dups.Settings(), nil
}

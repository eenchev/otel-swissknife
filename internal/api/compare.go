package api

import (
	"errors"
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/compare"
)

func (s *Server) compareRoutes(h route) {
	h("POST /api/v1/compare", withBody[compare.Spec](do(
		"Send the same captured items to 2 to 8 destinations, without retries, and compare the answers: "+
			"accepted and rejected items, codes, errors and latency", s.compare)))
}

func (s *Server) compare(r *http.Request) (compare.Result, error) {
	var spec compare.Spec
	if err := decode(r, &spec); err != nil {
		return compare.Result{}, err
	}
	res, err := compare.Run(r.Context(), spec, s.P.Captures.Items, s.P.Forward.Config)
	if errors.Is(err, capture.ErrNotFound) {
		return res, err
	}
	if err != nil {
		return res, badRequest(err)
	}
	return res, nil
}

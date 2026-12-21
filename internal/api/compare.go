package api

import (
	"errors"
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cluster"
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
	if s.isMain() {
		return s.remoteCompare(r, spec)
	}
	// A comparison sends up to 10000 items to each of 8 backends: one at a
	// time.
	if !s.comparing.CompareAndSwap(false, true) {
		return compare.Result{}, httpError{http.StatusConflict, "a comparison is running; try again when it ends"}
	}
	defer s.comparing.Store(false)
	res, err := compare.Run(r.Context(), spec, s.P.Captures.Items, s.P.Forward.Config)
	if errors.Is(err, capture.ErrNotFound) {
		return res, err
	}
	if err != nil {
		return res, badRequest(err)
	}
	return res, nil
}

// remoteCompare runs a compare on an ingestor with the items of Main: the
// newest spec.Limit items (default 1000) of the range.
func (s *Server) remoteCompare(r *http.Request, spec compare.Spec) (compare.Result, error) {
	if s.Remote == nil {
		return compare.Result{}, errNoCommands
	}
	raw, rs, err := specOf(spec)
	if err != nil {
		return compare.Result{}, err
	}
	limit := spec.Limit
	if limit <= 0 {
		limit = compare.DefaultLimit
	}
	cmd := cluster.Command{Kind: cluster.KindCompare, Spec: raw}
	if cmd.Items, err = s.itemSet(rs, limit); err != nil {
		return compare.Result{}, err
	}
	rep, ing, err := s.remoteRun(r, cmd, rs.dest())
	if err != nil {
		return compare.Result{}, err
	}
	return withIngestor[compare.Result](rep, ing)
}

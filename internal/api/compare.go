package api

import (
	"errors"
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/compare"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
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
	res, err := s.Compare(r.Context(), spec)
	switch {
	case errors.Is(err, app.ErrComparing):
		return res, httpError{http.StatusConflict, err.Error()}
	case err != nil && !errors.Is(err, capture.ErrNotFound):
		return res, badRequest(err)
	}
	return res, err
}

// remoteCompare runs a compare on an ingestor with the items of Main: the
// newest spec.Limit items (default 1000) of the range.
func (s *Server) remoteCompare(r *http.Request, spec compare.Spec) (compare.Result, error) {
	if s.Remote == nil {
		return compare.Result{}, errNoCommands
	}
	ctx, instance := r.Context(), r.URL.Query().Get("instance")
	err := spec.Check(func(name string) (config.Destination, bool) {
		_, err := s.Remote.Target(ctx, instance, name)
		return config.Destination{}, !errors.Is(err, forwarder.ErrNotFound)
	})
	if err != nil {
		return compare.Result{}, badRequest(err)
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
	var skipped int
	if cmd.Items, skipped, err = s.itemSet(rs, limit); err != nil {
		return compare.Result{}, err
	}
	out, err := s.remoteRun(r, cmd, rs.dest())
	if err != nil {
		return compare.Result{}, err
	}
	res, err := withIngestor[compare.Result](out.Report, out.Ingestor)
	res.Skipped += skipped
	return res, err
}

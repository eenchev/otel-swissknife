package api

import (
	"errors"
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/loadgen"
	"github.com/eenchev/otel-swissknife/internal/replay"
)

// runner is a manager of background runs: the load generator or replay.
type runner[Sp, St any] interface {
	Start(spec Sp) (St, error)
	List() []St
	Get(id string) (St, error)
	Stop(id string) error
}

// runDocs are the summaries of the routes of one runner.
type runDocs struct{ list, start, get, stop, off string }

// runRoutes adds list, start, get and stop under base. get returns nil
// when the runner is off; list wraps the statuses in the list answer.
func runRoutes[Sp, St, L any](h route, base string, d runDocs, get func() runner[Sp, St], list func([]St) L) {
	m := func() (runner[Sp, St], error) {
		if r := get(); r != nil {
			return r, nil
		}
		return nil, httpError{http.StatusNotFound, d.off}
	}
	h("GET "+base, do(d.list, func(*http.Request) (L, error) {
		r, err := m()
		if err != nil {
			var zero L
			return zero, err
		}
		return list(r.List()), nil
	}))
	h("POST "+base, withBody[Sp](do(d.start, func(req *http.Request) (St, error) {
		var zero St
		r, err := m()
		if err != nil {
			return zero, err
		}
		var spec Sp
		if err := decode(req, &spec); err != nil {
			return zero, err
		}
		st, err := r.Start(spec)
		switch {
		case errors.Is(err, capture.ErrNotFound):
			return zero, httpError{http.StatusNotFound, err.Error()}
		case err != nil:
			return zero, badRequest(err)
		}
		return st, nil
	})))
	h("GET "+base+"/{id}", do(d.get, func(req *http.Request) (St, error) {
		var zero St
		r, err := m()
		if err != nil {
			return zero, err
		}
		st, err := r.Get(req.PathValue("id"))
		if err != nil {
			return zero, httpError{http.StatusNotFound, err.Error()}
		}
		return st, nil
	}))
	h("POST "+base+"/{id}/stop", do(d.stop, func(req *http.Request) (St, error) {
		var zero St
		r, err := m()
		if err != nil {
			return zero, err
		}
		if err := r.Stop(req.PathValue("id")); err != nil {
			return zero, httpError{http.StatusNotFound, err.Error()}
		}
		return r.Get(req.PathValue("id"))
	}))
}

func (s *Server) loadRoutes(h route) {
	runRoutes(h, "/api/v1/loads", runDocs{
		"List the load-generator runs", "Start a load-generator run", "Get a load-generator run",
		"Stop a load-generator run", "the load generator is not enabled",
	}, func() runner[loadgen.Spec, loadgen.Status] {
		if s.Loads == nil {
			return nil
		}
		return s.Loads
	}, func(l []loadgen.Status) loadsAnswer { return loadsAnswer{Loads: l} })
}

func (s *Server) replayRoutes(h route) {
	runRoutes(h, "/api/v1/replays", runDocs{
		"List the replays", "Start a replay of a capture", "Get a replay", "Stop a replay", "replay is not enabled",
	}, func() runner[replay.Spec, replay.Status] {
		if s.Replays == nil {
			return nil
		}
		return s.Replays
	}, func(l []replay.Status) replaysAnswer { return replaysAnswer{Replays: l} })
}

package api

import (
	"errors"
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cluster"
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
type runDocs struct {
	list, start, get, stop, off string
	// main tells whether the process is Main: it has no destinations,
	// thus its runs are on the ingestors (remote).
	main   func() bool
	remote mainRuns
}

// runRoutes adds list, start, get and stop under base. get returns nil
// when the runner is off; list wraps the statuses in the list answer.
func runRoutes[Sp, St, L any](h route, base string, d runDocs, get func() runner[Sp, St], list func([]St) L) {
	rr := runRouter[Sp, St]{d: d, get: get}
	h("GET "+base, do(d.list, func(req *http.Request) (L, error) {
		var zero L
		if rr.onMain() {
			sts, err := rr.remoteList(req)
			return list(sts), err
		}
		r, err := rr.runner()
		if err != nil {
			return zero, err
		}
		return list(r.List()), nil
	}).withQuery("instance"))
	h("POST "+base, withBody[Sp](do(d.start, rr.start).withQuery("instance")))
	h("GET "+base+"/{id}", do(d.get, rr.one).withQuery("instance"))
	h("POST "+base+"/{id}/stop", do(d.stop, rr.stop).withQuery("instance"))
}

// runRouter holds the handlers of one kind of run.
type runRouter[Sp, St any] struct {
	d   runDocs
	get func() runner[Sp, St]
}

func (rr runRouter[Sp, St]) onMain() bool { return rr.d.main != nil && rr.d.main() }

func (rr runRouter[Sp, St]) runner() (runner[Sp, St], error) {
	if r := rr.get(); r != nil {
		return r, nil
	}
	return nil, httpError{http.StatusNotFound, rr.d.off}
}

func (rr runRouter[Sp, St]) remoteList(req *http.Request) ([]St, error) {
	runs, err := rr.d.remote.list(req)
	sts := make([]St, 0, len(runs))
	for _, x := range runs {
		if st, err := withIngestor[St](x.raw, x.ingestor); err == nil {
			sts = append(sts, st)
		}
	}
	return sts, err
}

func (rr runRouter[Sp, St]) start(req *http.Request) (St, error) {
	var zero St
	r, err := rr.runner()
	if err != nil {
		return zero, err
	}
	var spec Sp
	if err := decode(req, &spec); err != nil {
		return zero, err
	}
	if rr.onMain() {
		x, err := rr.d.remote.start(req, spec)
		if err != nil {
			return zero, err
		}
		return withIngestor[St](x.raw, x.ingestor)
	}
	st, err := r.Start(spec)
	switch {
	case errors.Is(err, capture.ErrNotFound):
		return zero, httpError{http.StatusNotFound, err.Error()}
	case err != nil:
		return zero, badRequest(err)
	}
	return st, nil
}

func (rr runRouter[Sp, St]) one(req *http.Request) (St, error) {
	var zero St
	if rr.onMain() {
		x, err := rr.d.remote.find(req, req.PathValue("id"))
		if err != nil {
			return zero, err
		}
		return withIngestor[St](x.raw, x.ingestor)
	}
	r, err := rr.runner()
	if err != nil {
		return zero, err
	}
	st, err := r.Get(req.PathValue("id"))
	if err != nil {
		return zero, httpError{http.StatusNotFound, err.Error()}
	}
	return st, nil
}

func (rr runRouter[Sp, St]) stop(req *http.Request) (St, error) {
	var zero St
	if rr.onMain() {
		x, err := rr.d.remote.stop(req, req.PathValue("id"))
		if err != nil {
			return zero, err
		}
		return withIngestor[St](x.raw, x.ingestor)
	}
	r, err := rr.runner()
	if err != nil {
		return zero, err
	}
	if err := r.Stop(req.PathValue("id")); err != nil {
		return zero, httpError{http.StatusNotFound, err.Error()}
	}
	return r.Get(req.PathValue("id"))
}

func (s *Server) loadRoutes(h route) {
	runRoutes(h, "/api/v1/loads", runDocs{
		"List the load-generator runs", "Start a load-generator run", "Get a load-generator run",
		"Stop a load-generator run", "the load generator is not enabled", s.isMain,
		mainRuns{s, cluster.RunLoads, cluster.KindLoadStart, loadgen.ErrNotFound},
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
		s.isMain,
		mainRuns{s, cluster.RunReplays, cluster.KindReplayStart, replay.ErrNotFound},
	}, func() runner[replay.Spec, replay.Status] {
		if s.Replays == nil {
			return nil
		}
		return s.Replays
	}, func(l []replay.Status) replaysAnswer { return replaysAnswer{Replays: l} })
}

// isMain tells whether the process is Main of a distributed setup.
func (s *Server) isMain() bool { return s.Live != nil }

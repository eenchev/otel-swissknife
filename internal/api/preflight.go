package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

// preflightPoll is how often Main reads the answers of a preflight.
const preflightPoll = 250 * time.Millisecond

// preflightError is a publish that the preflight blocked: the answer has
// the state of each member (HTTP 422).
type preflightError struct {
	msg string
	pf  cluster.Preflight
}

func (e preflightError) Error() string { return e.msg }

// preflightTimeout is the wait for the answers.
func (s *Server) preflightTimeout() time.Duration {
	if d := s.sharedStorage().PreflightTimeout.D(); d > 0 {
		return d
	}
	return 10 * time.Second
}

// preflight checks a candidate on each running ingestor before Main
// publishes it (docs/cluster.md#preflight). It returns the passed
// preflight, or preflightError with the members that did not say ok. A
// storage error is an error, never a pass.
func (s *Server) preflight(r *http.Request, b desiredBody) (cluster.Preflight, error) {
	snap, err := s.snapshot(r)
	if err != nil {
		return cluster.Preflight{}, err
	}
	if _, err := s.Preflight.Cleanup(r.Context(), time.Now()); err != nil {
		return cluster.Preflight{}, err
	}
	members, offline, _ := cluster.Members(snap, registry.RoleIngestor)
	c := cluster.NewCandidate(b.Version, b.Settings, cluster.Actor(r.Context()), members, offline, time.Now(),
		s.preflightTimeout())
	if err := s.Preflight.Create(r.Context(), c); err != nil {
		return cluster.Preflight{}, err
	}
	t := time.NewTicker(preflightPoll)
	defer t.Stop()
	for {
		pf, err := s.evaluate(r, c)
		if err != nil {
			return cluster.Preflight{}, err
		}
		if pf.Done {
			if !pf.Passed {
				return pf, preflightError{"the preflight failed on " + strings.Join(pf.Failing(), ", ") +
					": nothing is published; fix it, or publish anyway", pf}
			}
			return pf, nil
		}
		select {
		case <-r.Context().Done():
			return cluster.Preflight{}, r.Context().Err()
		case <-t.C:
		}
	}
}

// evaluate reads the answers of a candidate, with the boots that run now.
func (s *Server) evaluate(r *http.Request, c cluster.Candidate) (cluster.Preflight, error) {
	as, err := s.Preflight.Answers(r.Context(), c.ID)
	if err != nil {
		return cluster.Preflight{}, err
	}
	snap, err := s.snapshot(r)
	if err != nil {
		return cluster.Preflight{}, err
	}
	_, _, current := cluster.Members(snap, registry.RoleIngestor)
	return cluster.Evaluate(c, as, current, time.Now()), nil
}

// forcedNote is the audit of a publish anyway: the members of the failed
// preflight that did not say ok.
func (s *Server) forcedNote(r *http.Request, id string) (cluster.Note, error) {
	n := cluster.Note{Forced: true, Preflight: id}
	if id == "" {
		return n, nil
	}
	c, err := s.Preflight.Get(r.Context(), id)
	if err != nil {
		return n, badRequest(errors.New("no preflight " + id))
	}
	pf, err := s.evaluate(r, c)
	if err != nil {
		return n, err
	}
	n.Failing = pf.Failing()
	return n, nil
}

// preflightAnswer is the answer of a publish that the preflight blocked.
type preflightAnswer struct {
	Error     string            `json:"error"`
	Preflight cluster.Preflight `json:"preflight"`
}

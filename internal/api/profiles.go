package api

import (
	"errors"
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// profileRoutes are the routes of the profiles signal.
func (s *Server) profileRoutes(h route) {
	h("GET /api/v1/profiles/functions",
		do("Add up the functions of the captured profiles of one sample type", s.profileFunctions).
			withQuery("capture", "sample_type", "limit"))
	h("GET /api/v1/profiles/flame",
		do("Merge the stacks of the captured profiles of one sample type into a flame graph", s.profileFlame).
			withQuery("capture", "sample_type", "seq"))
}

// profileFlame reads the live tail of profiles, or ?capture=. ?seq= selects
// one item.
func (s *Server) profileFlame(r *http.Request) (capture.ProfileFlame, error) {
	sess, err := s.profileSession(r)
	if err != nil {
		return capture.ProfileFlame{}, err
	}
	out, err := sess.ProfileFlame(r.URL.Query().Get("sample_type"), uint64(max(intParam(r, "seq", 0), 0)))
	switch {
	case errors.Is(err, capture.ErrNotFound):
		// The capture is there, so the item is missing.
		return out, httpError{http.StatusNotFound, "item not in buffer (evicted?)"}
	case err != nil:
		return out, badRequest(err)
	}
	return out, nil
}

// profileSession is the capture of ?capture=, the live tail by default.
func (s *Server) profileSession(r *http.Request) (*capture.Session, error) {
	id := r.URL.Query().Get("capture")
	if id == "" {
		id = capture.TailID(model.Profiles)
	}
	return s.P.Captures.Session(id)
}

// profileFunctions reads the live tail of profiles, or ?capture=.
func (s *Server) profileFunctions(r *http.Request) (capture.ProfileFunctions, error) {
	sess, err := s.profileSession(r)
	if err != nil {
		return capture.ProfileFunctions{}, err
	}
	out, err := sess.ProfileFunctions(r.URL.Query().Get("sample_type"), intParam(r, "limit", 100))
	if err != nil {
		return out, badRequest(err)
	}
	return out, nil
}

package api

import (
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// profileRoutes are the routes of the profiles signal.
func (s *Server) profileRoutes(h route) {
	h("GET /api/v1/profiles/functions",
		do("Add up the functions of the captured profiles of one sample type", s.profileFunctions).
			withQuery("capture", "sample_type", "limit"))
}

// profileFunctions reads the live tail of profiles, or ?capture=.
func (s *Server) profileFunctions(r *http.Request) (capture.ProfileFunctions, error) {
	q := r.URL.Query()
	id := q.Get("capture")
	if id == "" {
		id = capture.TailID(model.Profiles)
	}
	sess, err := s.P.Captures.Session(id)
	if err != nil {
		return capture.ProfileFunctions{}, err
	}
	out, err := sess.ProfileFunctions(q.Get("sample_type"), intParam(r, "limit", 100))
	if err != nil {
		return out, badRequest(err)
	}
	return out, nil
}

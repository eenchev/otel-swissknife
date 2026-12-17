package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/eenchev/otel-swissknife/internal/bundle"
	"github.com/eenchev/otel-swissknife/internal/capture"
)

// maxBundle is the largest bundle that the import reads.
const maxBundle = 64 << 20

// importAnswer is the new capture and the stats of the bundle.
type importAnswer struct {
	Capture capture.Info `json:"capture"`
	Stats   bundle.Stats `json:"stats"`
}

func (s *Server) bundleRoutes(h route) {
	h("POST /api/v1/captures/import", withBody[bundle.Bundle](do(
		"Import a capture bundle as a new paused capture", s.importBundle)))
}

func (s *Server) bundleRaw(raw func(rawRoute, http.HandlerFunc)) {
	raw(rawRoute{
		"GET /api/v1/captures/{id}/bundle",
		"Get a capture bundle: the items, the filter, the counters and stats, with sensitive values masked",
		mimeJSON,
		[]string{"redact", "keys", "limit", "download"},
	}, s.getBundle)
}

// getBundle takes ?redact=false (masks by default), ?keys=a,b (more keys
// to mask), ?limit=N (newest items only) and ?download=1.
func (s *Server) getBundle(w http.ResponseWriter, r *http.Request) {
	sess, err := s.session(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	q := r.URL.Query()
	o := bundle.Options{Redact: q.Get("redact") != "false", From: s.Version}
	if k := q.Get("keys"); k != "" {
		o.Keys = strings.Split(k, ",")
	}
	if l := q.Get("limit"); l != "" {
		if o.Limit, err = strconv.Atoi(l); err != nil || o.Limit < 0 {
			writeErr(w, badRequest(errors.New("limit must be a number of at least 0")))
			return
		}
	}
	b, err := bundle.Make(sess, o)
	if err != nil {
		writeErr(w, err)
		return
	}
	if q.Get("download") == "1" {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="bundle-%s.json"`, b.Capture.ID))
	}
	writeJSON(w, http.StatusOK, b)
}

func (s *Server) importBundle(r *http.Request) (importAnswer, error) {
	var b bundle.Bundle
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBundle)).Decode(&b); err != nil {
		return importAnswer{}, badRequest(fmt.Errorf("bad bundle: %w", err))
	}
	info, err := bundle.Import(s.P.Captures, &b)
	if err != nil {
		return importAnswer{}, badRequest(err)
	}
	return importAnswer{Capture: info, Stats: b.Stats}, nil
}

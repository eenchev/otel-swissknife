package api

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/opstat"
)

// Meter counts the API requests for the self-metrics, and logs each one at
// the debug level. It goes around the authentication, so that it also
// counts the refused requests. Call Handler first: it knows the areas.
func (s *Server) Meter(next http.Handler) http.Handler {
	areas := map[string]bool{}
	for _, e := range s.endpoints {
		areas[areaOf(e.pattern)] = true
	}
	for _, r := range s.raw {
		areas[areaOf(r.pattern)] = true
	}
	delete(areas, "") // a raw route outside /api/v1/, such as /livez
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		start, rec := time.Now(), &recorder{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(rec, r)
		d, area := time.Since(start), areaOf(r.URL.Path)
		if !areas[area] {
			area = "other"
		}
		if rec.stream() {
			area = "stream" // open for as long as the page is
		}
		opstat.API.Observe(d, area, method(r.Method), strconv.Itoa(rec.code))
		slog.DebugContext(r.Context(), "api request", "method", r.Method, "path", r.URL.Path, "status", rec.code,
			"duration", d)
	})
}

// areaOf is the first part of the path after /api/v1/, of a request path
// or of a route pattern.
func areaOf(path string) string {
	_, rest, _ := strings.Cut(path, "/api/v1/")
	area, _, _ := strings.Cut(rest, "/")
	return area
}

// method keeps the label values to a closed list.
func method(m string) string {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete,
		http.MethodOptions:
		return m
	}
	return "other"
}

// recorder keeps the status code of an answer.
type recorder struct {
	http.ResponseWriter
	code  int
	wrote bool
}

func (r *recorder) WriteHeader(code int) {
	if !r.wrote {
		r.code, r.wrote = code, true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	r.wrote = true
	return r.ResponseWriter.Write(b)
}

// Unwrap gives http.ResponseController the real writer.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *recorder) stream() bool {
	return strings.HasPrefix(r.Header().Get("Content-Type"), "text/event-stream")
}

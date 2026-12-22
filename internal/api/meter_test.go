package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/opstat"
)

func TestMeter(t *testing.T) {
	s := &Server{}
	s.Handler() // the areas
	h := s.Meter(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/captures/x":
			http.Error(w, "no", http.StatusNotFound)
		case "/api/v1/captures/x/stream":
			w.Header().Set("Content-Type", "text/event-stream")
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Errorf("flush: %v", err)
			}
		default:
			_, _ = io.WriteString(w, "ok")
		}
	}))
	count := func(labels ...string) uint64 {
		for _, p := range opstat.API.Points() {
			if p.Labels[0] == labels[0] && p.Labels[1] == labels[1] && p.Labels[2] == labels[2] {
				return p.Count
			}
		}
		return 0
	}
	for _, c := range []struct{ method, path, area, label, code string }{
		{"GET", "/api/v1/captures/x", "captures", "GET", "404"},
		{"GET", "/api/v1/captures/x/stream", "stream", "GET", "200"},
		{"PUT", "/api/v1/self-metrics", "self-metrics", "PUT", "200"},
		{"HACK", "/api/v1/no-such-area", "other", "other", "200"},
		{"GET", "/api/no-such-version", "other", "GET", "200"},
	} {
		before := count(c.area, c.label, c.code)
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(c.method, c.path, http.NoBody))
		if count(c.area, c.label, c.code) != before+1 {
			t.Errorf("%s %s is not counted as %s %s %s: %+v", c.method, c.path, c.area, c.label, c.code, opstat.API.Points())
		}
	}
	n := len(opstat.API.Points())
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/assets/x.js", http.NoBody))
	if len(opstat.API.Points()) != n {
		t.Error("a file of the UI is counted")
	}
}

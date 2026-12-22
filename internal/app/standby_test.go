package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/selftel"
)

func TestStandby(t *testing.T) {
	s := &Standby{
		Page: config.StandbyPage{Status: 503, ContentType: "text/html; charset=utf-8"},
		Metrics: func() []*selftel.Family {
			return []*selftel.Family{selftel.RoleFamily(config.RoleMain)}
		},
		GuardMetrics: func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") == "" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				next.ServeHTTP(w, r)
			})
		},
	}
	get := func(h http.Handler, method, path, auth string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, http.NoBody)
		if auth != "" {
			r.Header.Set("Authorization", auth)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	ui := s.UI("/metrics")
	for _, c := range []struct {
		method, path, auth string
		code               int
		kind, body         string
	}{
		{"GET", "/", "", 503, "text/html; charset=utf-8", "This Main is a standby"},
		{"POST", "/any", "", 503, "text/html; charset=utf-8", "This Main is a standby"},
		{"GET", "/api/v1/status", "", 503, "application/json", `"error"`},
		{"GET", "/livez", "", 200, "", ""},
		{"GET", "/readyz", "", 200, "application/json", `"standby":true`},
		{"GET", "/leaderz", "", 503, "text/plain; charset=utf-8", "standby"},
		{"GET", "/metrics", "", 401, "", ""},
		{"GET", "/metrics", "x", 200, "text/plain; version=0.0.4; charset=utf-8", "otel_swissknife_role"},
	} {
		w := get(ui, c.method, c.path, c.auth)
		if w.Code != c.code || !strings.Contains(w.Body.String(), c.body) ||
			(c.kind != "" && w.Header().Get("Content-Type") != c.kind) {
			t.Errorf("%s %s: %d %v %q", c.method, c.path, w.Code, w.Header(), w.Body)
		}
	}
	// The page can hide the standby from a load balancer that cannot check
	// a path.
	s.Page = config.StandbyPage{Status: 200, ContentType: "text/plain", Page: "wait"}
	if w := get(ui, "GET", "/", ""); w.Code != 200 || w.Body.String() != "wait" ||
		w.Header().Get("Content-Type") != "text/plain" || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("own page: %d %v %q", w.Code, w.Header(), w.Body)
	}
	// Metrics with their own listener are not on the UI address.
	if w := get(s.UI(""), "GET", "/metrics", "x"); w.Body.String() != "wait" {
		t.Errorf("metrics on the UI address: %q", w.Body)
	}
	ops := s.Ops("/metrics")
	if w := get(ops, "GET", "/metrics", "x"); w.Code != 200 {
		t.Errorf("metrics listener: %d", w.Code)
	}
	if w := get(ops, "GET", "/", ""); w.Code != 404 {
		t.Errorf("the metrics listener has the page: %d", w.Code)
	}
}

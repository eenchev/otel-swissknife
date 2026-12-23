package app

import (
	"io"
	"net/http"
	"strings"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/selftel"
)

// defaultStandbyPage is the page without cluster.leader_election.standby.page. It
// loads itself again, thus a browser gets the UI after a failover.
const defaultStandbyPage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width">
<meta name="color-scheme" content="light dark">
<meta http-equiv="refresh" content="5">
<title>OTEL SwissKnife: standby</title>
<style>body{font:16px/1.5 system-ui,sans-serif;max-width:36rem;margin:15vh auto;padding:0 1rem}</style>
</head>
<body>
<h1>This Main is a standby</h1>
<p>Another replica is the leader and serves the UI. This page loads again every 5 seconds.</p>
</body>
</html>
`

// Standby is what a Main that does not lead serves: a page in place of the
// UI, an error in place of the API, the probes and a few metrics.
type Standby struct {
	Page config.StandbyPage
	// Metrics are its metrics, and GuardMetrics protects them (nil: open).
	Metrics      func() []*selftel.Family
	GuardMetrics func(http.Handler) http.Handler
}

// UI is the handler of the UI address. metricsPath is empty when the
// metrics have their own listener.
func (s *Standby) UI(metricsPath string) http.Handler {
	mux := s.probes(metricsPath)
	mux.HandleFunc("/", s.servePage)
	return mux
}

// Ops is the handler of the separate metrics listener.
func (s *Standby) Ops(metricsPath string) http.Handler { return s.probes(metricsPath) }

func (s *Standby) probes(metricsPath string) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /livez", (*Core)(nil).ServeLive)
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, http.StatusOK, `{"ready":true,"standby":true}`)
	})
	mux.HandleFunc("GET /leaderz", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "standby", http.StatusServiceUnavailable)
	})
	if metricsPath != "" {
		var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
			selftel.WritePrometheus(w, s.Metrics())
		})
		if s.GuardMetrics != nil {
			h = s.GuardMetrics(h)
		}
		mux.Handle("GET "+metricsPath, h)
	}
	return mux
}

// servePage answers all other paths with the status of the page.
func (s *Standby) servePage(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	if strings.HasPrefix(r.URL.Path, "/api/") {
		answer(w, s.Page.Status, `{"error":"this Main is a standby: another replica is the leader"}`)
		return
	}
	h.Set("Content-Type", s.Page.ContentType)
	w.WriteHeader(s.Page.Status)
	page := s.Page.Page
	if page == "" {
		page = defaultStandbyPage
	}
	_, _ = w.Write([]byte(page))
}

func answer(w http.ResponseWriter, code int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, body+"\n")
}

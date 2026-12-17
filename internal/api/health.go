package api

import (
	"net/http"
	"sync/atomic"

	"github.com/eenchev/otel-swissknife/internal/receiver"
)

// health holds the state the readiness check reports beyond the receivers.
type health struct {
	draining atomic.Bool
}

// SetDraining marks the process as shutting down: /readyz answers 503 from
// then on, so a load balancer or Kubernetes stops sending new traffic while
// in-flight requests finish. /livez keeps answering 200.
func (s *Server) SetDraining() { s.health.draining.Store(true) }

// readiness is the JSON body of /readyz.
type readiness struct {
	Ready     bool              `json:"ready"`
	Reason    string            `json:"reason,omitempty"`
	Receivers []receiver.Status `json:"receivers,omitempty"`
}

func (s *Server) healthRoutes(raw func(rawRoute, http.HandlerFunc)) {
	live := func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) }
	raw(rawRoute{"GET /livez", "Liveness: the process serves HTTP", "text/plain", nil}, live)
	raw(rawRoute{"GET /readyz", "Readiness: every enabled receiver listens (503 when not ready)", mimeJSON, nil},
		s.readyz)
}

// readyz answers 200 when the process accepts OTLP: the config is loaded
// (the server only starts after that) and every receiver that is enabled
// is listening. It answers 503 while shutting down or when an enabled
// receiver failed to bind or stopped.
func (s *Server) readyz(w http.ResponseWriter, _ *http.Request) {
	r := s.readiness()
	code := http.StatusOK
	if !r.Ready {
		code = http.StatusServiceUnavailable
	}
	writeJSON(w, code, r)
}

func (s *Server) readiness() readiness {
	if s.health.draining.Load() {
		return readiness{Reason: "shutting down"}
	}
	if s.Receivers == nil {
		return readiness{Ready: true}
	}
	st := s.Receivers.Status()
	for i := range st {
		enabled := !st[i].Config.Disabled && st[i].Config.Listen != ""
		if enabled && !st[i].Running {
			return readiness{Reason: st[i].Kind + " receiver is not listening", Receivers: st}
		}
	}
	return readiness{Ready: true, Receivers: st}
}

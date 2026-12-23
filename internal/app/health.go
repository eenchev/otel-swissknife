package app

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/receiver"
)

// SetDraining marks the process as shutting down: /readyz answers 503 from
// then on, so a load balancer or Kubernetes stops sending new traffic while
// in-flight requests finish. /livez keeps answering 200.
func (c *Core) SetDraining() { c.draining.Store(true) }

// OpsHandler serves only /livez, /readyz and the metrics on metricsPath
// (empty: no metrics). It is the handler of the separate metrics listener
// (telemetry.metrics.prometheus.listen), the only HTTP server of the
// ingestor and analyzer roles: no UI, no API. The probes are always open.
func (c *Core) OpsHandler(metricsPath string) http.Handler {
	c.Init()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /livez", c.ServeLive)
	mux.HandleFunc("GET /readyz", c.ServeReady)
	if metricsPath != "" {
		mux.Handle("GET "+metricsPath, c.MetricsHandler())
	}
	return mux
}

// ServeLive answers 200: the process serves HTTP.
func (*Core) ServeLive(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) }

// ServeLeader answers 200: the process serves the UI and the API. Only a
// standby Main answers 503 on this path (docs/high-availability.md).
func (*Core) ServeLeader(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("leader\n")) }

// ServeReady answers 200 when the process accepts OTLP: the config is
// loaded (the server only starts after that) and every receiver that is
// enabled is listening. It answers 503 while shutting down or when an
// enabled receiver failed to bind or stopped.
func (c *Core) ServeReady(w http.ResponseWriter, req *http.Request) {
	r := c.readiness()
	w.Header().Set("Content-Type", "application/json")
	if !r.Ready {
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(r); err != nil {
		slog.DebugContext(req.Context(), "writing the readiness", "err", err)
	}
}

// readiness is the JSON body of /readyz.
type readiness struct {
	Ready     bool              `json:"ready"`
	Reason    string            `json:"reason,omitempty"`
	Receivers []receiver.Status `json:"receivers,omitempty"`
}

// Ready tells if the process accepts OTLP, and why it does not.
func (c *Core) Ready() (ready bool, reason string) {
	r := c.readiness()
	return r.Ready, r.Reason
}

func (c *Core) readiness() readiness {
	if c.draining.Load() {
		return readiness{Reason: "shutting down"}
	}
	if c.Receivers == nil {
		return readiness{Ready: true}
	}
	st := c.Receivers.Status()
	for i := range st {
		enabled := !bool(st[i].Config.Disabled) && st[i].Config.Listen != ""
		if enabled && !st[i].Running {
			return readiness{Reason: st[i].Kind + " receiver is not listening", Receivers: st}
		}
	}
	return readiness{Ready: true, Receivers: st}
}

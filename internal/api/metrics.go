package api

import (
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/selftel"
)

// metrics serves the troubleshooter's own metrics in Prometheus format.
func (s *Server) metrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	selftel.WritePrometheus(w, append(selftel.Collect(s.P, s.Version, s.Revision), selftel.OpAMPFamilies(s.OpAMP)...))
}

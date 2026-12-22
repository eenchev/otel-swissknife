package api

import (
	"net/http"
	"time"

	"github.com/eenchev/otel-swissknife/internal/procstat"
)

// healthAnswer is the health of the process itself. It has nothing about the
// OTLP traffic: that is in the overview.
type healthAnswer struct {
	Ready bool `json:"ready"`
	// Reason tells why the process is not ready.
	Reason   string    `json:"reason,omitempty"`
	Role     string    `json:"role"`
	Version  string    `json:"version"`
	Revision string    `json:"revision"`
	Started  time.Time `json:"started"`
	procstat.Usage
	Inspection inspection `json:"inspection"`
}

func (s *Server) healthRoutes(h route) {
	h("GET /api/v1/health",
		do("Get the health of the process: readiness, version, start time, memory and the inspection queue", s.health))
}

func (s *Server) health(*http.Request) (healthAnswer, error) {
	ready, reason := s.Ready()
	return healthAnswer{
		Ready: ready, Reason: reason, Role: s.Role(), Version: s.Version, Revision: s.Revision, Started: s.started,
		Usage: procstat.UsageNow(), Inspection: s.inspection(),
	}, nil
}

func (s *Server) inspection() inspection {
	depth, capacity := s.P.InspectionQueue()
	return inspection{Dropped: s.P.InspectionDropped(), QueueDepth: depth, QueueCapacity: capacity}
}

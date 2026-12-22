package api

import (
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/colgen"
)

func (s *Server) collectorRoutes(h route) {
	h("GET /api/v1/collector-config", do(
		"Make an OpenTelemetry Collector config from the live settings, with notes and lint findings",
		notOnMain(s, "main has no pipeline to make a Collector config from: the receivers and destinations are in "+
			"the config of each ingestor", s.collectorConfig)))
}

// collectorConfig turns the live settings into a Collector config. Header
// values and passwords become ${env:...} placeholders.
func (s *Server) collectorConfig(*http.Request) (colgen.Result, error) {
	return colgen.Generate(s.LiveConfig()), nil
}

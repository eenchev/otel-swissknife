package api

import (
	"net/http"

	"go.yaml.in/yaml/v3"

	"github.com/eenchev/otel-swissknife/internal/colgen"
	"github.com/eenchev/otel-swissknife/internal/config"
)

func (s *Server) collectorRoutes(h route) {
	h("GET /api/v1/collector-config", do(
		"Make an OpenTelemetry Collector config from the live settings (Main: of an ingestor), with notes and lint findings",
		s.collectorConfig).withQuery("instance"))
}

// collectorConfig turns the live settings into a Collector config. Header
// values and passwords become ${env:...} placeholders.
func (s *Server) collectorConfig(r *http.Request) (colgen.Result, error) {
	cfg := s.LiveConfig()
	if s.isMain() {
		var err error
		if cfg, err = s.ingestorConfig(r); err != nil {
			return colgen.Result{}, err
		}
		cfg.Captures = s.LiveConfig().Captures // Main has them
	}
	return colgen.Generate(cfg), nil
}

// ingestorConfig is the redacted live config of the ingestor (or the
// analyzer) in ?instance= on Main; without it, of the first ingestor.
func (s *Server) ingestorConfig(r *http.Request) (*config.Config, error) {
	y, err := s.Live.Config(r.Context(), r.URL.Query().Get("instance"))
	if err != nil {
		return nil, httpError{http.StatusNotFound, err.Error()}
	}
	var c config.Config
	if err := yaml.Unmarshal([]byte(y), &c); err != nil {
		return nil, err
	}
	return &c, nil
}

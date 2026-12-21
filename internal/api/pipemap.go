package api

import (
	"context"
	"time"

	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipemap"
)

// pipelineMap is the map: the flows into the proxy, and the destinations.
type pipelineMap struct {
	pipemap.Report
	Destinations []pipemap.Destination `json:"destinations"`
}

// mapRoutes are the pipeline map routes.
func (s *Server) mapRoutes(h route) {
	findingRoutes(s, h, "/api/v1/map", "the pipeline map", s.pipelineMap, func(sig model.Signal) { s.P.Map.Reset(sig) })
}

// pipelineMap is the map of one signal, or of all when sig is "".
func (s *Server) pipelineMap(sig model.Signal) pipelineMap {
	if s.Live != nil {
		r, ds := s.Live.Map(context.Background(), sig)
		return pipelineMap{Report: r, Destinations: ds}
	}
	return pipelineMap{Report: s.P.Map.Report(sig, time.Now()), Destinations: cluster.MapDestinations(s.P.Forward.List())}
}

package api

import (
	"net/http"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipemap"
)

// mapDest is a destination on the pipeline map.
type mapDest struct {
	Name        string         `json:"name"`
	Protocol    string         `json:"protocol"`
	Signals     []model.Signal `json:"signals"`
	Disabled    bool           `json:"disabled"`
	Health      string         `json:"health"`
	SentItems   uint64         `json:"sent_items"`
	FailedItems uint64         `json:"failed_items"`
	Dropped     uint64         `json:"dropped_requests"`
}

// pipelineMap is the map: the flows into the proxy, and the destinations.
type pipelineMap struct {
	pipemap.Report
	Destinations []mapDest `json:"destinations"`
}

// mapRoutes are the pipeline map routes.
func (s *Server) mapRoutes(h route) {
	h("GET /api/v1/map", do("Get the pipeline map", s.pipelineMap).withQuery("signal"))
	h("DELETE /api/v1/map", do("Remove the pipeline map data", s.resetPipelineMap))
}

// pipelineMap takes an optional ?signal=.
func (s *Server) pipelineMap(r *http.Request) (pipelineMap, error) {
	var sig model.Signal
	if q := r.URL.Query().Get("signal"); q != "" {
		var err error
		if sig, err = model.ParseSignal(q); err != nil {
			return pipelineMap{}, badRequest(err)
		}
	}
	out := pipelineMap{Report: s.P.Map.Report(sig, time.Now()), Destinations: []mapDest{}}
	for _, d := range s.P.Forward.List() {
		out.Destinations = append(out.Destinations, mapDest{
			Name: d.Config.Name, Protocol: d.Config.Protocol, Signals: d.Config.Signals,
			Disabled: d.Config.Disabled, Health: d.Health, SentItems: d.SentItems,
			FailedItems: d.FailedItems, Dropped: d.DroppedReqs,
		})
	}
	return out, nil
}

func (s *Server) resetPipelineMap(*http.Request) (okAnswer, error) {
	s.P.Map.Reset()
	return okResult, nil
}

package api

import (
	"net/http"
	"slices"

	"github.com/eenchev/otel-swissknife/internal/config"
)

// metricGroup is a self-metric group with its state.
type metricGroup struct {
	config.MetricGroup
	Enabled bool `json:"enabled"`
}

type selfMetricsBody struct {
	Groups []metricGroup `json:"groups"`
}

func (s *Server) selfMetricRoutes(h route) {
	h("GET /api/v1/self-metrics", do("List the self-metric groups and if they are on. On Main: of itself, or of "+
		"the instance",
		perInstance(s, s.selfMetricsOf, s.selfMetrics)).withQuery("instance"))
	h("PUT /api/v1/self-metrics", withBody[config.SelfMetrics](
		do("Turn self-metric groups on or off. On Main: of itself, or of the instance",
			perInstance(s, s.publishSelfMetrics,
				autosaved(s, unmanaged(s, "self_metrics", s.updateSelfMetrics)))).withQuery("instance")))
}

func (s *Server) selfMetrics(*http.Request) (selfMetricsBody, error) {
	b := groupsBody(s.Role(), s.SelfMetrics.Get())
	if s.Election == nil { // a Main without leader_election has no such metrics
		b.Groups = slices.DeleteFunc(b.Groups, func(g metricGroup) bool { return g.Name == config.GroupLeaderElection })
	}
	return b, nil
}

// groupsBody are the groups that role has, with their state in m.
func groupsBody(role string, m config.SelfMetrics) selfMetricsBody {
	on := m.Resolved()
	out := selfMetricsBody{Groups: make([]metricGroup, 0, len(config.MetricGroups))}
	has := config.GroupsOf(role)
	for _, g := range config.MetricGroups {
		if !slices.Contains(has, g.Name) {
			continue
		}
		out.Groups = append(out.Groups, metricGroup{MetricGroup: g, Enabled: on[g.Name]})
	}
	return out
}

// updateSelfMetrics replaces the group settings: a group that is not set
// keeps its default.
func (s *Server) updateSelfMetrics(r *http.Request) (selfMetricsBody, error) {
	var c config.SelfMetrics
	if err := decode(r, &c); err != nil {
		return selfMetricsBody{}, err
	}
	if err := s.SelfMetrics.Set(c); err != nil {
		return selfMetricsBody{}, badRequest(err)
	}
	s.SyncHistograms()
	return s.selfMetrics(r)
}

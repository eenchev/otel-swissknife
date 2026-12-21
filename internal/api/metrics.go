package api

import (
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/selftel"
)

// metrics serves the troubleshooter's own metrics in Prometheus format,
// only the groups that are on.
func (s *Server) metrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	selftel.WritePrometheus(w, s.SelfMetricFamilies())
}

// SelfMetricFamilies are the self-metrics of the groups that are on, for
// /metrics and the OTLP export.
func (s *Server) SelfMetricFamilies() []*selftel.Family {
	all := append(selftel.Collect(s.P, s.Version, s.Revision), selftel.OpAMPFamilies(s.OpAMP)...)
	all = append(all, selftel.HistoryFamilies(s.History)...)
	all = append(all, selftel.IngestFamilies(s.Writer)...)
	all = append(all, selftel.AnalyzerFamilies(s.Analyzer)...)
	all = append(all, selftel.RoleFamily(s.role()))
	return selftel.Filter(all, s.SelfMetrics.Get())
}

// role is the runtime role of the process.
func (s *Server) role() string {
	if s.Config == nil || s.Config.Runtime.Role == "" {
		return config.RoleStandalone
	}
	return s.Config.Runtime.Role
}

// metricGroup is a self-metric group with its state.
type metricGroup struct {
	config.MetricGroup
	Enabled bool `json:"enabled"`
}

type selfMetricsBody struct {
	Groups []metricGroup `json:"groups"`
}

func (s *Server) selfMetricRoutes(h route) {
	h("GET /api/v1/self-metrics", do("List the self-metric groups and if they are on", s.selfMetrics))
	h("PUT /api/v1/self-metrics", withBody[config.SelfMetrics](
		do("Turn self-metric groups on or off", autosaved(s, s.updateSelfMetrics))))
}

func (s *Server) selfMetrics(*http.Request) (selfMetricsBody, error) {
	on := s.SelfMetrics.Get().Resolved()
	out := selfMetricsBody{Groups: make([]metricGroup, 0, len(config.MetricGroups))}
	for _, g := range config.MetricGroups {
		out.Groups = append(out.Groups, metricGroup{MetricGroup: g, Enabled: on[g.Name]})
	}
	return out, nil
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
	s.syncHistograms()
	return s.selfMetrics(r)
}

// syncHistograms keeps the destination histograms on while the group
// destination_histograms is on, so a change of the group in the UI takes
// effect at once.
func (s *Server) syncHistograms() {
	if s.P == nil || s.P.Forward == nil {
		return
	}
	s.P.Forward.SetHistograms(s.SelfMetrics.Get().Resolved()[groupHistograms])
}

const groupHistograms = "destination_histograms"

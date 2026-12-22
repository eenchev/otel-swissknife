package api

import (
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/selftel"
)

// On Main, the own settings (self-metric groups, own logs and OTLP export)
// of another process are overrides of that instance, and the service
// attributes are cluster-wide settings (docs/cluster.md#settings-from-main).

// mainAttributes puts the service attributes of the setup in b: the
// published ones, else the ones that an ingestor runs.
func (s *Server) mainAttributes(r *http.Request, b *settingsBody) error {
	cur, _, err := s.Desired.Read(r.Context(), "")
	if err != nil {
		return err
	}
	if a := cur.Settings.ServiceAttributes; a != nil {
		b.ServiceAttributes = *a
	} else if cfg, err := s.ingestorConfig(r); err == nil {
		b.ServiceAttributes = cfg.ServiceAttributes
	}
	return nil
}

// perInstance runs other for ?instance= on Main, with the live config of
// that instance; else it runs local, for this process.
func perInstance[A any](s *Server, other func(*http.Request, *config.Config) (A, error),
	local func(*http.Request) (A, error),
) func(*http.Request) (A, error) {
	return func(r *http.Request) (A, error) {
		if !s.isMain() || r.URL.Query().Get("instance") == "" {
			return local(r)
		}
		cfg, err := s.ingestorConfig(r)
		if err != nil {
			var zero A
			return zero, err
		}
		return other(r, cfg)
	}
}

// publishOwn publishes a version of the overrides of the instance of the
// request, which runs cfg.
func (s *Server) publishOwn(r *http.Request, cfg *config.Config, change func(*config.DesiredSettings)) error {
	set := s.ingestorSettings()
	if cfg.Runtime.Role == config.RoleAnalyzer {
		set = s.analyzerSettings()
	}
	return s.publishTo(r, set, r.URL.Query().Get("instance"), func(d *config.DesiredSettings) error {
		change(d)
		return nil
	})
}

func (*Server) selfTelemetryOf(_ *http.Request, cfg *config.Config) (selfTelemetryBody, error) {
	return selfTelemetryBody{
		Settings: selftel.SettingsOf(cfg.Telemetry), MetricsPath: cfg.Telemetry.Metrics.Prometheus.Path,
		LogsOTLP: targetOf(cfg.Telemetry.Logs.OTLP), MetricsOTLP: targetOf(cfg.Telemetry.Metrics.OTLP),
	}, nil
}

func (s *Server) publishSelfTelemetry(r *http.Request, cfg *config.Config) (selfTelemetryBody, error) {
	var t config.TelemetryTuning
	if err := decode(r, &t); err != nil {
		return selfTelemetryBody{}, err
	}
	if err := s.publishOwn(r, cfg, func(d *config.DesiredSettings) {
		if d.Telemetry != nil {
			t = d.Telemetry.Merge(t)
		}
		d.Telemetry = &t
	}); err != nil {
		return selfTelemetryBody{}, err
	}
	t.Apply(&cfg.Telemetry)
	return s.selfTelemetryOf(r, cfg)
}

func (*Server) selfMetricsOf(_ *http.Request, cfg *config.Config) (selfMetricsBody, error) {
	return groupsBody(cfg.Runtime.Role, cfg.SelfMetrics), nil
}

func (s *Server) publishSelfMetrics(r *http.Request, cfg *config.Config) (selfMetricsBody, error) {
	var m config.SelfMetrics
	if err := decode(r, &m); err != nil {
		return selfMetricsBody{}, err
	}
	if err := s.publishOwn(r, cfg, func(d *config.DesiredSettings) { d.SelfMetrics = &m }); err != nil {
		return selfMetricsBody{}, err
	}
	return groupsBody(cfg.Runtime.Role, m), nil
}

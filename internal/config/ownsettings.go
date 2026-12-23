package config

import (
	"maps"
	"slices"
)

// OwnSettings are the settings that all roles have: the names of the
// services and the own logs and metrics of the process.
type OwnSettings struct {
	// ServiceAttributes are cluster-wide only: all processes must give an
	// item the same service.
	ServiceAttributes *[]string        `json:"service_attributes,omitempty"`
	SelfMetrics       *SelfMetrics     `json:"self_metrics,omitempty"`
	Telemetry         *TelemetryTuning `json:"telemetry,omitempty"`
}

// TelemetryTuning changes the own logs and the own OTLP export: the fields
// that the standalone API can change. The export targets stay locked.
type TelemetryTuning struct {
	LogLevel        *string   `json:"log_level,omitempty"`
	LogFormat       *string   `json:"log_format,omitempty"`
	LogsExport      *bool     `json:"logs_export,omitempty"`
	MetricsExport   *bool     `json:"metrics_export,omitempty"`
	MetricsInterval *Duration `json:"metrics_interval,omitempty"`
}

// Merge is t with the fields that next sets.
func (t TelemetryTuning) Merge(next TelemetryTuning) TelemetryTuning {
	for _, f := range []struct{ dst, v **string }{{&t.LogLevel, &next.LogLevel}, {&t.LogFormat, &next.LogFormat}} {
		if *f.v != nil {
			*f.dst = *f.v
		}
	}
	for _, f := range []struct{ dst, v **bool }{
		{&t.LogsExport, &next.LogsExport}, {&t.MetricsExport, &next.MetricsExport},
	} {
		if *f.v != nil {
			*f.dst = *f.v
		}
	}
	if next.MetricsInterval != nil {
		t.MetricsInterval = next.MetricsInterval
	}
	return t
}

// Apply writes the fields that t sets into c.
func (t TelemetryTuning) Apply(c *Telemetry) {
	set(&c.Logs.Level, t.LogLevel)
	set(&c.Logs.Format, t.LogFormat)
	set(&c.Metrics.Interval, t.MetricsInterval)
	logs, metrics := c.LogsExport(), c.MetricsExport()
	set(&logs, t.LogsExport)
	set(&metrics, t.MetricsExport)
	c.SetExports(logs, metrics)
}

func (s OwnSettings) empty() bool {
	return s.ServiceAttributes == nil && s.SelfMetrics == nil && s.Telemetry == nil
}

func (s OwnSettings) applyTo(c *Config) {
	if s.ServiceAttributes != nil {
		c.ServiceAttributes = slices.Clone(*s.ServiceAttributes)
	}
	if s.SelfMetrics != nil {
		c.Telemetry.Metrics.SelfMetrics = SelfMetrics{Groups: maps.Clone(s.SelfMetrics.Groups)}
	}
	if s.Telemetry != nil {
		s.Telemetry.Apply(&c.Telemetry)
	}
}

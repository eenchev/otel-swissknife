package selftel

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
)

// Interval limits of the own OTLP metrics export.
const (
	MinInterval = time.Second
	MaxInterval = time.Hour
)

// Live holds the settings of the own logs and OTLP export that the UI can
// change while the proxy runs: the log level and format, if each OTLP export is on,
// and the metrics interval. The OTLP endpoints come from the config only.
type Live struct {
	level      slog.LevelVar
	logsOff    atomic.Bool
	jsonLogs   atomic.Bool
	metricsOff atomic.Bool
	interval   atomic.Int64
	changed    chan struct{}
	// LogsOTLP and MetricsOTLP are the export targets of the config, or
	// nil. They never change.
	LogsOTLP, MetricsOTLP *config.Destination
	// process is who the process is in a distributed setup; nil in a
	// standalone process.
	process atomic.Pointer[Process]
	// console writes only to stderr, for the errors of the own export.
	console *slog.Logger
}

// Process names one process of a distributed setup.
type Process struct{ Role, Instance string }

// Identify puts the role and the instance id on each log line, and in the
// OTLP resource of the own logs and metrics.
func (l *Live) Identify(p Process) { l.process.Store(&p) }

// Settings are the settings of Live that can change.
type Settings struct {
	LogLevel        string          `json:"log_level"`
	LogFormat       string          `json:"log_format"`
	LogsExport      bool            `json:"logs_export"`
	MetricsExport   bool            `json:"metrics_export"`
	MetricsInterval config.Duration `json:"metrics_interval"`
}

// NewLive makes the live settings from the config. It fails on a bad level.
func NewLive(t config.Telemetry) (*Live, error) {
	l := &Live{changed: make(chan struct{}, 1), LogsOTLP: target(t.Logs.OTLP), MetricsOTLP: target(t.Metrics.OTLP)}
	if err := l.Set(SettingsOf(t)); err != nil {
		return nil, err
	}
	l.console = slog.New(newConsole(l, os.Stderr))
	return l, nil
}

func target(d *config.Destination) *config.Destination {
	if d == nil || d.Endpoint == "" {
		return nil
	}
	return d
}

// SettingsOf takes the settings out of a config.
func SettingsOf(t config.Telemetry) Settings {
	return Settings{
		LogLevel: t.Logs.Level, LogFormat: t.Logs.Format, LogsExport: !t.Logs.OTLPDisabled,
		MetricsExport: !t.Metrics.OTLPDisabled, MetricsInterval: t.Metrics.Interval,
	}
}

// Apply writes the settings into a config.
func (s Settings) Apply(t *config.Telemetry) {
	t.Logs.Level = s.LogLevel
	t.Logs.Format = s.LogFormat
	t.Logs.OTLPDisabled = !s.LogsExport
	t.Metrics.OTLPDisabled = !s.MetricsExport
	t.Metrics.Interval = s.MetricsInterval
}

// ParseLevel reads debug, info, warn or error.
func ParseLevel(s string) (slog.Level, error) {
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(s)); err != nil {
		return 0, fmt.Errorf("log level must be debug, info, warn or error, got %q", s)
	}
	return lvl, nil
}

// Set applies new settings at once. An empty level is info, and a zero
// interval is 30s.
func (l *Live) Set(s Settings) error {
	lvl, err := ParseLevel(cmp.Or(s.LogLevel, "info"))
	if err != nil {
		return err
	}
	format := strings.ToLower(cmp.Or(s.LogFormat, "text"))
	if format != "text" && format != "json" {
		return fmt.Errorf("log format must be text or json, got %q", s.LogFormat)
	}
	iv := s.MetricsInterval.D()
	if iv == 0 {
		iv = 30 * time.Second
	}
	if iv < MinInterval || iv > MaxInterval {
		return errors.New("metrics interval must be from 1s to 1h")
	}
	l.level.Set(lvl)
	l.jsonLogs.Store(format == "json")
	l.logsOff.Store(!s.LogsExport)
	l.metricsOff.Store(!s.MetricsExport)
	if old := l.interval.Swap(int64(iv)); old != int64(iv) {
		select {
		case l.changed <- struct{}{}:
		default:
		}
	}
	return nil
}

// Get gives the settings that apply now.
func (l *Live) Get() Settings {
	return Settings{
		LogLevel: strings.ToLower(l.level.Level().String()), LogFormat: l.format(), LogsExport: !l.logsOff.Load(),
		MetricsExport: !l.metricsOff.Load(), MetricsInterval: config.Duration(l.Interval()),
	}
}

func (l *Live) format() string {
	if l.jsonLogs.Load() {
		return "json"
	}
	return "text"
}

// Level is the log level for slog handlers.
func (l *Live) Level() slog.Leveler { return &l.level }

// Interval is the metrics export interval.
func (l *Live) Interval() time.Duration { return time.Duration(l.interval.Load()) }

func (l *Live) logsOn() bool    { return l.LogsOTLP != nil && !l.logsOff.Load() }
func (l *Live) metricsOn() bool { return l.MetricsOTLP != nil && !l.metricsOff.Load() }

// Package app is the core of a running process, for all roles: the live
// config and its changes, the state of the pipeline for Main, the
// commands of Main, the self-metrics and the health. The REST API
// (internal/api) is a layer on top of it; the ingestor and the analyzer
// use only this package (docs/architecture.md).
package app

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/eenchev/otel-swissknife/internal/analyzer"
	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/history"
	"github.com/eenchev/otel-swissknife/internal/leader"
	"github.com/eenchev/otel-swissknife/internal/loadgen"
	"github.com/eenchev/otel-swissknife/internal/opamp"
	"github.com/eenchev/otel-swissknife/internal/opampclient"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/replay"
	"github.com/eenchev/otel-swissknife/internal/selftel"
	"github.com/eenchev/otel-swissknife/internal/semconv"
)

// Core holds the parts of a running process. Set the fields before the
// first use, then call Init.
type Core struct {
	P         *pipeline.Pipeline
	Receivers *receiver.Receivers
	Config    *config.Config // initial config, used for config export
	// File saves runtime changes back to the config file; nil disables it.
	File     *config.File
	Version  string
	Revision string
	Composer *compose.Sender
	// Replays runs replays of captures; nil disables them.
	Replays *replay.Manager
	// History is the stats history; nil when it is off.
	History *history.Engine
	// Loads runs the load generator; nil disables it.
	Loads *loadgen.Manager
	// OpAMP is the OpAMP server; nil when it is off.
	OpAMP *opamp.Server
	// OpAMPClient is the state of the OpAMP client; nil when it is off.
	OpAMPClient func() opampclient.Status
	// Writer are the counters of the archive writer of an ingestor; nil
	// in the other roles.
	Writer *archive.WriterStats
	// Analyzer are the counters of an analyzer; nil in the other roles.
	Analyzer *analyzer.Stats
	// Settings applies the settings of Main in an ingestor or an analyzer;
	// nil in the other roles.
	Settings *cluster.Applier
	// Cluster is Main's view of the distributed setup; nil in the other
	// roles.
	Cluster *cluster.View
	// Live is Main's view of the traffic of the ingestors: the stats and
	// requests pages read it; nil in the other roles.
	Live *cluster.LiveView
	// Election is the state of the leader election of Main; nil without
	// leader_election.
	Election func() leader.Stats
	// SelfMetrics are the self-metric groups that are on; nil has the defaults.
	SelfMetrics *selftel.Groups
	// Telemetry has the log level and the own OTLP export settings that
	// the UI can change; nil makes them from Config.
	Telemetry *selftel.Live
	// Registry is the Weaver registry of the contract checks; nil has none.
	Registry *semconv.Store

	initOnce sync.Once
	// changing serializes the changes of the live config: the edits of the
	// UI and API, the reload and the desired settings of Main.
	changing sync.Mutex
	// desired is the deployment config of an ingestor or an analyzer and
	// the desired settings that it applied.
	desired desiredState
	// draining is set while the process shuts down.
	draining atomic.Bool
	// GuardMetrics protects the metrics path (telemetry.metrics.prometheus.auth);
	// nil: open.
	GuardMetrics func(http.Handler) http.Handler
	// comparing is set while a destination comparison runs: one at a time.
	comparing atomic.Bool
}

// Init sets the defaults of the fields that are not set, once.
func (c *Core) Init() {
	c.initOnce.Do(func() {
		if c.SelfMetrics == nil {
			c.SelfMetrics = selftel.NewGroups(config.SelfMetrics{})
		}
		if c.Telemetry == nil {
			c.Telemetry = c.defaultTelemetry()
		}
		c.SyncHistograms()
	})
}

// defaultTelemetry makes the live telemetry settings from the config, or
// the defaults when the config has none or a bad one.
func (c *Core) defaultTelemetry() *selftel.Live {
	if c.Config != nil {
		if l, err := selftel.NewLive(c.Config.Telemetry); err == nil {
			return l
		}
	}
	l, _ := selftel.NewLive(config.Telemetry{}) // the defaults are valid
	return l
}

// Role is the runtime role of the process.
func (c *Core) Role() string {
	if c.Config == nil || c.Config.Runtime.Role == "" {
		return config.RoleStandalone
	}
	return c.Config.Runtime.Role
}

// Change runs fn, which changes the live config, and then saves the
// config when autosave is on. The changes run one at a time, each with
// its save: an older config never overwrites a newer one in the file. An
// autosave failure does not fail the change; the UI shows it.
func (c *Core) Change(ctx context.Context, fn func() error) error {
	c.changing.Lock()
	defer c.changing.Unlock()
	err := fn()
	if err == nil && c.File != nil {
		cfg := c.SavedConfig()
		if aerr := c.File.AutoSave(cfg); aerr != nil {
			slog.WarnContext(ctx, "autosave failed", "error", aerr)
		} else if c.File.Autosave() {
			c.desired.base.Store(cfg)
		}
	}
	return err
}

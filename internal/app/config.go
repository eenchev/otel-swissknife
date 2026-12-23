package app

import (
	"errors"
	"fmt"
	"log/slog"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/selftel"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/transform"
)

// ErrNoFile is the answer when the process has no config file support.
var ErrNoFile = errors.New("config file support is not enabled")

// SaveConfig writes the live config to the file, or to path when the
// process started without one; force writes over a file that changed on
// disk.
func (c *Core) SaveConfig(path string, force bool) error {
	if c.File == nil {
		return ErrNoFile
	}
	c.changing.Lock()
	defer c.changing.Unlock()
	cfg := c.SavedConfig()
	if err := c.File.Save(cfg, path, force); err != nil {
		return err
	}
	c.desired.base.Store(cfg)
	return nil
}

// SetAutosave turns autosave on or off and saves: the file then has the
// setting too. When the save fails, the setting does not change.
func (c *Core) SetAutosave(on bool) error {
	if c.File == nil {
		return ErrNoFile
	}
	c.changing.Lock()
	defer c.changing.Unlock()
	c.File.SetAutosave(on)
	cfg := c.SavedConfig()
	if err := c.File.Save(cfg, "", false); err != nil {
		c.File.SetAutosave(!on)
		return err
	}
	c.desired.base.Store(cfg)
	return nil
}

// SavedConfig is the live config as a save writes it: the sections that an
// OpAMP server manages stay as the config file has them.
func (c *Core) SavedConfig() *config.Config {
	return c.LiveConfig().Restored(c.deployment(), c.Managed())
}

// LiveConfig is the initial config with the receivers, response mode,
// destinations and (non-tail) captures as they are now.
func (c *Core) LiveConfig() *config.Config {
	cfg := *c.Config
	for kind, l := range cfg.Receivers.Listeners() {
		*l = c.Receivers.Config(kind)
	}
	cfg.Receivers.Kafka = c.Receivers.KafkaConfig()
	cfg.ResponseMode = c.P.Forward.Mode()
	cfg.ServiceAttributes = ServiceAttributes()
	if c.File != nil {
		cfg.File.Autosave = c.File.Autosave()
	}
	cfg.Destinations = c.P.Forward.Configs()
	cfg.Processors = c.P.Processors().Config()
	cfg.Limits = c.P.Limits()
	cfg.ClockSkew = c.P.Clock.Settings()
	cfg.Duplicates = c.P.Dups.Settings()
	if c.Registry != nil {
		cfg.Contracts.Registry = c.Registry.Paths()
	}
	cfg.SelfMetrics = c.SelfMetrics.Get()
	c.Telemetry.Get().Apply(&cfg.Telemetry)
	if smp := c.P.Sampler(); smp != nil {
		cfg.Sampling = smp.Config()
	}
	cfg.Captures = nil
	for _, c := range c.P.Captures.List("") {
		if !c.Tail {
			cfg.Captures = append(cfg.Captures, c.Definition)
		}
	}
	return &cfg
}

// Reload reads the config file again and applies its receivers, response
// mode, destinations, processors, limits, sampling, clock-skew and duplicate
// settings and the self-metric groups. SIGHUP and the reload endpoint call
// it. The chart of every signal marks the reload.
func (c *Core) Reload() error {
	err := c.reload()
	text := "config reloaded"
	if err != nil {
		text = "config reload failed: " + err.Error()
	}
	c.P.Stats.Event(stats.EventReload, text)
	return err
}

// checkRole refuses a reloaded config with another role.
func (c *Core) checkRole(cfg *config.Config) error {
	if c.Config != nil && cfg.Runtime.Role != c.Config.Runtime.Role {
		return fmt.Errorf("runtime.role changed from %s to %s: a role change needs a restart",
			c.Config.Runtime.Role, cfg.Runtime.Role)
	}
	return nil
}

func (c *Core) reload() error {
	if c.File == nil {
		return ErrNoFile
	}
	c.changing.Lock()
	defer c.changing.Unlock()
	return c.File.Reload(func(cfg *config.Config) error {
		if err := c.checkRole(cfg); err != nil {
			return err
		}
		full, fits := c.withDesired(cfg)
		if !fits && len(c.Managed()) > 0 {
			return errors.New("the config of the OpAMP server does not fit the config file")
		}
		if err := c.applyOrRestore(full); err != nil {
			return err
		}
		c.desired.base.Store(cfg)
		if !fits {
			c.desired.cluster, c.desired.own = config.DesiredSettings{}, config.DesiredSettings{}
		}
		return nil
	})
}

// applyOrRestore applies the runtime settings of cfg, all or nothing: on
// an error it puts the previous settings back. The caller holds
// c.changing.
func (c *Core) applyOrRestore(cfg *config.Config) error {
	// The processors compile before anything changes: config.Validate does
	// not compile them.
	if _, err := transform.Compile(cfg.Processors); err != nil {
		return err
	}
	prev := c.LiveConfig()
	err := c.applyRuntime(cfg)
	if err == nil {
		return nil
	}
	if rerr := c.applyRuntime(prev); rerr != nil {
		slog.Error("config: restoring the previous settings", "err", rerr)
	}
	return err
}

// applyRuntime applies the runtime settings of cfg: receivers, response
// mode, destinations, processors, limits, sampling, detectors and the
// self-metrics.
func (c *Core) applyRuntime(cfg *config.Config) error {
	listeners := map[string]config.Listener{}
	for kind, l := range cfg.Receivers.Listeners() {
		listeners[kind] = *l
	}
	if err := c.Receivers.ApplyAll(listeners); err != nil {
		return err
	}
	if !config.Same(c.Receivers.KafkaConfig(), cfg.Receivers.Kafka) {
		if err := c.Receivers.ApplyKafka(cfg.Receivers.Kafka); err != nil {
			return err
		}
	}
	if err := c.P.Forward.SetMode(cfg.ResponseMode); err != nil {
		return err
	}
	model.SetServiceAttributes(cfg.ServiceAttributes)
	if err := c.syncDestinations(cfg.Destinations); err != nil {
		return err
	}
	if err := c.P.SetProcessors(cfg.Processors); err != nil {
		return err
	}
	if err := c.P.SetLimits(cfg.Limits); err != nil {
		return err
	}
	// The same sampling goes on: its counters stay, and its traces wait for
	// their decision.
	if smp := c.P.Sampler(); smp == nil || !config.Same(smp.Config(), cfg.Sampling) {
		if err := c.P.SetSampling(cfg.Sampling); err != nil {
			return err
		}
	}
	if err := errors.Join(c.Registry.Set(cfg.Contracts.Registry),
		c.P.SetClockSkew(cfg.ClockSkew), c.P.SetDuplicates(cfg.Duplicates)); err != nil {
		return err
	}
	return c.applyStats(cfg)
}

// applyStats applies the self-metrics groups and the telemetry of a
// reloaded config.
func (c *Core) applyStats(cfg *config.Config) error {
	if c.SelfMetrics != nil {
		if err := c.SelfMetrics.Set(cfg.SelfMetrics); err != nil {
			return err
		}
	}
	c.SyncHistograms()
	return c.Telemetry.Set(selftel.SettingsOf(cfg.Telemetry))
}

// syncDestinations makes the live destinations equal to want, leaving
// unchanged ones running.
func (c *Core) syncDestinations(want []config.Destination) error {
	keep := map[string]config.Destination{}
	for _, d := range want {
		keep[d.Name] = d
	}
	for _, d := range c.P.Forward.Configs() {
		if _, ok := keep[d.Name]; !ok {
			if err := c.P.Forward.Remove(d.Name); err != nil {
				return err
			}
		}
	}
	for _, d := range want {
		cur, ok := c.P.Forward.Config(d.Name)
		var err error
		switch {
		case !ok:
			_, err = c.P.Forward.Add(d)
		case !config.Same(cur, d):
			_, err = c.P.Forward.Update(d.Name, d)
		}
		if err != nil {
			return err
		}
	}
	names := make([]string, len(want))
	for i, d := range want {
		names[i] = d.Name
	}
	c.P.Forward.Reorder(names)
	return nil
}

// SyncHistograms keeps the destination histograms on while the group
// destination_histograms is on, so a change of the group in the UI takes
// effect at once. An ingestor always keeps them: Main has the group, which
// tells whether Main shows and exports the histograms of the ingestors.
func (c *Core) SyncHistograms() {
	if c.P == nil || c.P.Forward == nil {
		return
	}
	c.P.Forward.SetHistograms(c.Role() == config.RoleIngestor || c.HistogramsOn())
}

// HistogramsOn tells whether the group destination_histograms is on.
func (c *Core) HistogramsOn() bool { return c.SelfMetrics.Get().Resolved()[groupHistograms] }

const groupHistograms = "destination_histograms"

// ServiceAttributes are the service attributes of the live config: nil when
// service.name only.
func ServiceAttributes() []string {
	if k := model.ServiceAttributes(); len(k) > 0 {
		return k
	}
	return nil
}

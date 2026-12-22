package app

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"sync/atomic"

	"go.yaml.in/yaml/v3"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/transform"
)

// desiredState is the deployment config of an ingestor (its config
// file) and the desired settings of Main that it applied on top.
// Core.changing guards cluster and own.
type desiredState struct {
	// base is nil until the first reload: Core.Config then applies.
	base    atomic.Pointer[config.Config]
	cluster config.DesiredSettings
	own     config.DesiredSettings
	// managed are the sections that an OpAMP server manages.
	managed atomic.Pointer[[]string]
}

// withDesired is cfg (a reloaded config file) with the applied desired
// settings, or cfg alone and false when they do not fit it any more. The
// caller holds c.changing.
func (c *Core) withDesired(cfg *config.Config) (out *config.Config, fits bool) {
	d := &c.desired
	if d.cluster.Empty() && d.own.Empty() {
		return cfg, true
	}
	out, err := config.ApplyDesired(cfg, c.Role(), d.cluster, d.own)
	if err != nil {
		slog.Warn("the desired settings do not fit the reloaded config; the config file applies", "err", err)
		return cfg, false
	}
	return out, true
}

// FollowAttributes sets the service attributes that Main published, else
// the ones of the config file: Main has no other desired settings.
func (c *Core) FollowAttributes(published *[]string) {
	c.changing.Lock()
	defer c.changing.Unlock()
	if published == nil {
		published = &c.deployment().ServiceAttributes
	}
	model.SetServiceAttributes(*published)
}

// deployment is the deployment config: the config file as the process
// last loaded it.
func (c *Core) deployment() *config.Config {
	return cmp.Or(c.desired.base.Load(), c.Config)
}

// ApplyDesired applies the desired settings of Main on top of the
// deployment config, all or nothing: on an error the previous settings
// stay active (docs/cluster.md#settings-from-main).
func (c *Core) ApplyDesired(clusterWide, own config.DesiredSettings) error {
	c.changing.Lock()
	defer c.changing.Unlock()
	cfg, err := config.ApplyDesired(c.deployment(), c.Role(), clusterWide, own)
	if err != nil {
		return err
	}
	if err := c.applyOrRestore(cfg); err != nil {
		return err
	}
	c.desired.cluster, c.desired.own = clusterWide, own
	c.P.Stats.Event(stats.EventReload, "desired settings of Main applied")
	return nil
}

// CheckDesired validates settings on the deployment config as
// ApplyDesired does, without applying them: for the preflight of Main.
// It returns a fingerprint of the deployment config.
func (c *Core) CheckDesired(clusterWide, own config.DesiredSettings) (string, error) {
	base := c.deployment()
	fp := fingerprint(base)
	cfg, err := config.ApplyDesired(base, c.Role(), clusterWide, own)
	if err != nil {
		return fp, err
	}
	_, err = transform.Compile(cfg.Processors)
	return fp, err
}

// fingerprint identifies a config without its secrets.
func fingerprint(cfg *config.Config) string {
	b, err := yaml.Marshal(cfg.Redacted())
	if err != nil {
		return ""
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

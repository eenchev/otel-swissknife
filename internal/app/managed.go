package app

import (
	"reflect"
	"slices"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// ManagedError is the refusal of a change in the UI, the API or an MCP
// tool of a section that an OpAMP server manages.
type ManagedError struct{ Section string }

func (e ManagedError) Error() string {
	return e.Section + " is managed by OpAMP: change it on the OpAMP server"
}

// Managed are the sections of the config that an OpAMP server manages
// (docs/opamp-client.md).
func (c *Core) Managed() []string {
	if p := c.desired.managed.Load(); p != nil {
		return *p
	}
	return nil
}

// SetManaged sets the sections that an OpAMP server manages.
func (c *Core) SetManaged(sections []string) { c.desired.managed.Store(&sections) }

// Unmanaged refuses a change of the section when an OpAMP server manages
// it.
func (c *Core) Unmanaged(section string) error {
	if slices.Contains(c.Managed(), section) {
		return ManagedError{section}
	}
	return nil
}

// AppliedRemote are the settings that the last ApplyRemote applied.
func (c *Core) AppliedRemote() config.DesiredSettings {
	c.changing.Lock()
	defer c.changing.Unlock()
	return c.desired.cluster
}

// ApplyRemote applies the settings that an OpAMP server sent to this
// process, all or nothing. A section that set does not have any more goes
// back to the config file. On Main, these are only its own logs and
// metrics: the other sections go to the ingestors and the analyzers.
func (c *Core) ApplyRemote(set config.DesiredSettings) error {
	c.changing.Lock()
	defer c.changing.Unlock()
	sections := set.Sections()
	if c.Role() == config.RoleMain {
		set = config.DesiredSettings{OwnSettings: config.OwnSettings{SelfMetrics: set.SelfMetrics, Telemetry: set.Telemetry}}
	}
	if !reflect.DeepEqual(set, c.desired.cluster) {
		file := append(set.Sections(), c.desired.cluster.Sections()...)
		base := c.LiveConfig().Restored(c.deployment(), file)
		cfg, err := config.ApplyDesired(base, c.Role(), set, config.DesiredSettings{})
		if err != nil {
			return err
		}
		if err := c.applyOrRestore(cfg); err != nil {
			return err
		}
		c.desired.cluster = set
		c.P.Stats.Event(stats.EventReload, "config of the OpAMP server applied")
	}
	c.SetManaged(sections)
	return nil
}

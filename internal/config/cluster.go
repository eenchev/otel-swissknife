package config

import (
	"errors"
	"time"
)

// Cluster sets how the distributed roles work together through the shared
// storage (docs/cluster.md).
type Cluster struct {
	// StatusInterval is the time between two status snapshots of the
	// process (the heartbeat that Main reads). Default 10s.
	StatusInterval Duration `yaml:"status_interval,omitempty" json:"status_interval,omitempty"`
	// SettleTime is how long a change of the live analyzers or of an
	// ingestor must stay before the cluster acts on it: the analyzers move
	// leases, Main sends its commands to a new ingestor boot. Default 1m.
	SettleTime Duration `yaml:"settle_time,omitempty" json:"settle_time,omitempty"`
	// ShowGone is how long Main still shows a process that stopped or
	// went away in the diagram of the Cluster page. Default 1h.
	ShowGone Duration `yaml:"show_gone,omitempty" json:"show_gone,omitempty"`
	// Commands are the commands of Main that an ingestor runs.
	Commands ClusterCommands `yaml:"commands,omitempty" json:"commands"`
	// Settings are the settings that Main publishes.
	Settings ClusterSettings `yaml:"settings,omitempty" json:"settings"`
	// LeaderElection runs more than one replica of Main; off by default.
	LeaderElection LeaderElection `yaml:"leader_election,omitempty" json:"leader_election"`
}

// ClusterCommands sets how an ingestor runs the commands of Main (the Send
// page of Main, docs/cluster.md#commands-from-main).
type ClusterCommands struct {
	Disabled Disabled `yaml:"enabled,omitempty" json:"enabled"`
	// PollInterval is how often the ingestor reads the commands. Default 1s.
	PollInterval Duration `yaml:"poll_interval,omitempty" json:"poll_interval,omitempty"`
}

// ClusterSettings sets who can publish the settings of the ingestors and
// the analyzers, and which process applies them
// (docs/cluster.md#settings-from-main).
type ClusterSettings struct {
	// Disabled makes an ingestor or an analyzer use only its config file.
	Disabled Disabled `yaml:"enabled,omitempty" json:"enabled"`
	// Editors are the users of Main (basic:<name>, oidc:<email> or
	// anonymous) that can change the settings. Empty: nobody, the settings
	// are read-only.
	Editors []string `yaml:"editors,omitempty" json:"editors,omitempty"`
	// TrafficEditors can also switch receivers and destinations on or
	// off and inject faults: changes that can stop production traffic.
	TrafficEditors []string `yaml:"traffic_editors,omitempty" json:"traffic_editors,omitempty"`
	// PreflightTimeout is how long Main waits for the running instances
	// to check a candidate of the cluster-wide settings (default 10s).
	PreflightTimeout Duration `yaml:"preflight_timeout,omitempty" json:"preflight_timeout,omitempty"`
}

// validate checks the times and sets the defaults.
func (c *Cluster) validate() error {
	switch {
	case c.StatusInterval < 0 || c.Commands.PollInterval < 0 || c.SettleTime < 0:
		return errors.New("cluster: status_interval, settle_time and commands.poll_interval must not be negative")
	case c.Settings.PreflightTimeout < 0 || c.Settings.PreflightTimeout > Duration(5*time.Minute):
		return errors.New("cluster.settings.preflight_timeout must be from 0 (default 10s) to 5m")
	case c.ShowGone < 0 || c.ShowGone > Duration(24*time.Hour):
		return errors.New("cluster.show_gone must be from 0 (default 1h) to 24h")
	}
	orDefault(&c.StatusInterval, Duration(10*time.Second))
	orDefault(&c.SettleTime, Duration(time.Minute))
	orDefault(&c.ShowGone, Duration(time.Hour))
	orDefault(&c.Commands.PollInterval, Duration(time.Second))
	orDefault(&c.Settings.PreflightTimeout, Duration(10*time.Second))
	return nil
}

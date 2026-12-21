package config

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"go.yaml.in/yaml/v3"
)

// The scopes of the settings that Main publishes for the ingestors
// (docs/cluster.md#settings-from-main).
const (
	// ScopeCluster are the defaults of all ingestors.
	ScopeCluster = "cluster"
	// ScopeInstance are the overrides of one ingestor.
	ScopeInstance = "instance"
)

// DesiredSettings are the runtime settings that Main publishes for the
// ingestors. A nil (or absent) field keeps the value of the deployment
// config. The fields are a closed list: addresses, credentials, TLS,
// storage and the topology stay as the deployment config has them.
type DesiredSettings struct {
	// Cluster-wide defaults.
	ResponseMode *string      `json:"response_mode,omitempty"`
	Processors   *[]Processor `json:"processors,omitempty"`
	Sampling     *Sampling    `json:"sampling,omitempty"`
	SelfMetrics  *SelfMetrics `json:"self_metrics,omitempty"`
	// Instance overrides.
	Receivers    map[string]ReceiverSwitch    `json:"receivers,omitempty"`
	Destinations map[string]DestinationTuning `json:"destinations,omitempty"`
}

// ReceiverSwitch turns a receiver of the deployment config on or off. Its
// address and TLS stay locked.
type ReceiverSwitch struct {
	Disabled bool `json:"disabled"`
}

// DestinationTuning changes the tuning of a destination of the
// deployment config. Its type, endpoint, headers and TLS stay locked.
type DestinationTuning struct {
	Disabled    *bool     `json:"disabled,omitempty"`
	Timeout     *Duration `json:"timeout,omitempty"`
	Compression *string   `json:"compression,omitempty"`
	Retry       *Retry    `json:"retry,omitempty"`
	Queue       *Queue    `json:"queue,omitempty"`
	Batch       *Batch    `json:"batch,omitempty"`
	Faults      *Faults   `json:"faults,omitempty"`
}

// Empty tells whether the settings change nothing.
func (s DesiredSettings) Empty() bool {
	return s.ResponseMode == nil && s.Processors == nil && s.Sampling == nil && s.SelfMetrics == nil &&
		len(s.Receivers) == 0 && len(s.Destinations) == 0
}

// Disruptive tells whether the settings switch receivers or destinations
// or inject faults: changes that can stop production traffic.
func (s DesiredSettings) Disruptive() bool {
	if len(s.Receivers) > 0 {
		return true
	}
	for _, t := range s.Destinations {
		if t.Disabled != nil || t.Faults != nil {
			return true
		}
	}
	return false
}

// Check refuses the fields that the scope cannot set: the cluster-wide
// defaults have no receivers and destinations, the overrides of one
// ingestor have only those.
func (s DesiredSettings) Check(scope string) error {
	switch scope {
	case ScopeCluster:
		if len(s.Receivers) > 0 || len(s.Destinations) > 0 {
			return errors.New("receivers and destinations are overrides of one ingestor, not cluster-wide settings")
		}
	case ScopeInstance:
		if s.ResponseMode != nil || s.Processors != nil || s.Sampling != nil || s.SelfMetrics != nil {
			return errors.New("response_mode, processors, sampling and self_metrics are cluster-wide settings")
		}
	default:
		return fmt.Errorf("unknown settings scope %q", scope)
	}
	return nil
}

// ApplyDesired returns a copy of base with the cluster-wide defaults and
// then the overrides of one ingestor. It validates the result as a
// config file; base does not change.
func ApplyDesired(base *Config, cluster, instance DesiredSettings) (*Config, error) {
	if err := errors.Join(cluster.Check(ScopeCluster), instance.Check(ScopeInstance)); err != nil {
		return nil, err
	}
	c, err := clone(base)
	if err != nil {
		return nil, err
	}
	if cluster.ResponseMode != nil {
		c.ResponseMode = *cluster.ResponseMode
	}
	if cluster.Processors != nil {
		c.Processors = slices.Clone(*cluster.Processors)
	}
	if cluster.Sampling != nil {
		c.Sampling = *cluster.Sampling
	}
	if cluster.SelfMetrics != nil {
		c.SelfMetrics = SelfMetrics{Groups: maps.Clone(cluster.SelfMetrics.Groups)}
	}
	if err := applyOverrides(c, instance); err != nil {
		return nil, err
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c, nil
}

// applyOverrides applies the receiver switches and the destination tuning
// of one ingestor. A name that the deployment config does not have is an
// error.
func applyOverrides(c *Config, s DesiredSettings) error {
	ls := c.Receivers.Listeners()
	for _, kind := range slices.Sorted(maps.Keys(s.Receivers)) {
		l, ok := ls[kind]
		if !ok || l.Listen == "" {
			return fmt.Errorf("receivers: %q is not a receiver of the ingestor config", kind)
		}
		l.Disabled = s.Receivers[kind].Disabled
	}
	for _, name := range slices.Sorted(maps.Keys(s.Destinations)) {
		i := slices.IndexFunc(c.Destinations, func(d Destination) bool { return d.Name == name })
		if i < 0 {
			return fmt.Errorf("destinations: %q is not a destination of the ingestor config", name)
		}
		s.Destinations[name].applyTo(&c.Destinations[i])
	}
	return nil
}

func (t DestinationTuning) applyTo(d *Destination) {
	if t.Disabled != nil {
		d.Disabled = *t.Disabled
	}
	if t.Timeout != nil {
		d.Timeout = *t.Timeout
	}
	if t.Compression != nil {
		d.Compression = *t.Compression
	}
	if t.Retry != nil {
		d.Retry = *t.Retry
	}
	if t.Queue != nil {
		d.Queue = *t.Queue
	}
	if t.Batch != nil {
		b := *t.Batch
		d.Batch = &b
	}
	if t.Faults != nil {
		f := *t.Faults
		d.Faults = &f
	}
}

// clone is a deep copy of c, through YAML: the YAML fields include the
// credentials, which the JSON form leaves out.
func clone(c *Config) (*Config, error) {
	b, err := yaml.Marshal(c)
	if err != nil {
		return nil, err
	}
	var out Config
	if err := yaml.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CheckTuning validates the tuning of one destination as far as it can
// without the destination: Main checks it before it publishes.
func CheckTuning(name string, t DestinationTuning) error {
	d := Destination{Name: name, Type: TypeBlackhole}
	t.applyTo(&d)
	return d.Normalize()
}

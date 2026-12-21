package config

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"go.yaml.in/yaml/v3"
)

// The scopes of the settings that Main publishes for the ingestors and
// the analyzers (docs/cluster.md#settings-from-main).
const (
	// ScopeCluster are the defaults of all ingestors.
	ScopeCluster = "cluster"
	// ScopeInstance are the overrides of one ingestor.
	ScopeInstance = "instance"
	// ScopeAnalyzerCluster are the defaults of all analyzers.
	ScopeAnalyzerCluster = "analyzer-cluster"
	// ScopeAnalyzer are the overrides of one analyzer.
	ScopeAnalyzer = "analyzer"
)

// ScopesOf are the cluster-wide and the instance scope of a role: the
// analyzer scopes for the analyzer role, else the ingestor scopes.
func ScopesOf(role string) (clusterWide, instance string) {
	if role == RoleAnalyzer {
		return ScopeAnalyzerCluster, ScopeAnalyzer
	}
	return ScopeCluster, ScopeInstance
}

// DesiredSettings are the runtime settings that Main publishes for the
// ingestors and the analyzers. A nil (or absent) field keeps the value of
// the deployment config. The fields are a closed list: addresses,
// credentials, TLS, storage, identity and the topology stay as the
// deployment config has them.
type DesiredSettings struct {
	// Cluster-wide defaults of the ingestors.
	ResponseMode *string      `json:"response_mode,omitempty"`
	Processors   *[]Processor `json:"processors,omitempty"`
	Sampling     *Sampling    `json:"sampling,omitempty"`
	SelfMetrics  *SelfMetrics `json:"self_metrics,omitempty"`
	// Instance overrides of one ingestor.
	Receivers    map[string]ReceiverSwitch    `json:"receivers,omitempty"`
	Destinations map[string]DestinationTuning `json:"destinations,omitempty"`
	// Detector settings of the analyzers: the cluster-wide defaults and
	// the overrides of one analyzer.
	Limits     *Limits     `json:"limits,omitempty"`
	Duplicates *Duplicates `json:"duplicates,omitempty"`
	ClockSkew  *ClockSkew  `json:"clock_skew,omitempty"`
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
	return !s.ingestorWide() && len(s.Receivers) == 0 && len(s.Destinations) == 0 && !s.detectors()
}

func (s DesiredSettings) ingestorWide() bool {
	return s.ResponseMode != nil || s.Processors != nil || s.Sampling != nil || s.SelfMetrics != nil
}

func (s DesiredSettings) detectors() bool {
	return s.Limits != nil || s.Duplicates != nil || s.ClockSkew != nil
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
// defaults of the ingestors have no receivers and destinations, the
// overrides of one ingestor have only those, and the analyzer scopes have
// only the detector settings.
func (s DesiredSettings) Check(scope string) error {
	overrides := len(s.Receivers) > 0 || len(s.Destinations) > 0
	switch scope {
	case ScopeCluster, ScopeInstance:
		if s.detectors() {
			return errors.New("limits, duplicates and clock_skew are settings of the analyzers")
		}
		if scope == ScopeCluster && overrides {
			return errors.New("receivers and destinations are overrides of one ingestor, not cluster-wide settings")
		}
		if scope == ScopeInstance && s.ingestorWide() {
			return errors.New("response_mode, processors, sampling and self_metrics are cluster-wide settings")
		}
	case ScopeAnalyzerCluster, ScopeAnalyzer:
		if overrides || s.ingestorWide() {
			return errors.New("the analyzers take only limits, duplicates and clock_skew")
		}
	default:
		return fmt.Errorf("unknown settings scope %q", scope)
	}
	return nil
}

// ApplyDesired returns a copy of base with the cluster-wide defaults and
// then the overrides of one instance of role. It validates the result as
// a config file; base does not change.
func ApplyDesired(base *Config, role string, cluster, instance DesiredSettings) (*Config, error) {
	cs, is := ScopesOf(role)
	if err := errors.Join(cluster.Check(cs), instance.Check(is)); err != nil {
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
	cluster.applyDetectors(c)
	instance.applyDetectors(c)
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c, nil
}

// applyDetectors sets the detector settings of the analyzers.
func (s DesiredSettings) applyDetectors(c *Config) {
	if s.Limits != nil {
		c.Limits = *s.Limits
	}
	if s.Duplicates != nil {
		c.Duplicates = *s.Duplicates
	}
	if s.ClockSkew != nil {
		c.ClockSkew = *s.ClockSkew
	}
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

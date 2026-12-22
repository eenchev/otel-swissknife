package config

import (
	"bytes"
	"errors"
	"fmt"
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
	// ScopeStandalone are the settings that a standalone process gets from
	// an OpAMP server (docs/opamp-client.md).
	ScopeStandalone = "standalone"
)

// ScopesOf are the cluster-wide and the instance scope of a role: the
// analyzer scopes for the analyzer role, else the ingestor scopes. A
// standalone process has no overrides: only the tests use its instance
// scope.
func ScopesOf(role string) (clusterWide, instance string) {
	switch role {
	case RoleAnalyzer:
		return ScopeAnalyzerCluster, ScopeAnalyzer
	case RoleStandalone:
		return ScopeStandalone, ScopeInstance
	}
	return ScopeCluster, ScopeInstance
}

// DesiredSettings are the runtime settings that Main publishes for the
// ingestors and the analyzers. A nil (or absent) field keeps the value of
// the deployment config. The fields are a closed list: addresses,
// credentials, TLS, storage, identity and the topology stay as the
// deployment config has them.
type DesiredSettings struct {
	// OwnSettings are for all scopes.
	OwnSettings
	// Cluster-wide defaults of the ingestors.
	ResponseMode *string      `json:"response_mode,omitempty"`
	Processors   *[]Processor `json:"processors,omitempty"`
	Sampling     *Sampling    `json:"sampling,omitempty"`
	// Instance overrides of one ingestor.
	Receivers    map[string]ReceiverTuning    `json:"receivers,omitempty"`
	Destinations map[string]DestinationTuning `json:"destinations,omitempty"`
	// Blackholes are the black hole destinations that Main adds.
	Blackholes map[string]DestinationTuning `json:"blackholes,omitempty"`
	// Detector settings of the analyzers: the cluster-wide defaults and
	// the overrides of one analyzer.
	Limits     *Limits     `json:"limits,omitempty"`
	Duplicates *Duplicates `json:"duplicates,omitempty"`
	ClockSkew  *ClockSkew  `json:"clock_skew,omitempty"`
}

// Empty tells whether the settings change nothing.
func (s DesiredSettings) Empty() bool {
	return s.empty() && !s.ingestorWide() && !s.overrides() && !s.detectors()
}

func (s DesiredSettings) overrides() bool {
	return len(s.Receivers) > 0 || len(s.Destinations) > 0 || len(s.Blackholes) > 0
}

func (s DesiredSettings) ingestorWide() bool {
	return s.ResponseMode != nil || s.Processors != nil || s.Sampling != nil
}

func (s DesiredSettings) detectors() bool {
	return s.Limits != nil || s.Duplicates != nil || s.ClockSkew != nil
}

// Disruptive tells whether the settings change receivers, switch
// destinations, change what they get or inject faults: changes that can
// stop production traffic.
func (s DesiredSettings) Disruptive() bool {
	if len(s.Receivers) > 0 {
		return true
	}
	for _, m := range []map[string]DestinationTuning{s.Destinations, s.Blackholes} {
		for _, t := range m {
			if t.disruptive() {
				return true
			}
		}
	}
	return false
}

// Check refuses the fields that the scope cannot set: the cluster-wide
// defaults of the ingestors have no receivers and destinations, the
// overrides of one ingestor have no cluster-wide settings, and the
// analyzer scopes have the detector settings. All scopes have the own
// settings, but the service attributes are cluster-wide only.
func (s DesiredSettings) Check(scope string) error {
	overrides := s.overrides()
	if s.ServiceAttributes != nil && (scope == ScopeInstance || scope == ScopeAnalyzer) {
		return errors.New("service_attributes is a cluster-wide setting")
	}
	switch scope {
	case ScopeStandalone:
		if overrides {
			return errors.New("receivers and destinations are overrides of one ingestor")
		}
	case ScopeCluster, ScopeInstance:
		return s.checkIngestor(scope)
	case ScopeAnalyzerCluster, ScopeAnalyzer:
		if overrides || s.ingestorWide() {
			return errors.New("the analyzers take only limits, duplicates, clock_skew, service_attributes, " +
				"self_metrics and telemetry")
		}
	default:
		return fmt.Errorf("unknown settings scope %q", scope)
	}
	return nil
}

// checkIngestor is Check for the scopes of the ingestors.
func (s DesiredSettings) checkIngestor(scope string) error {
	switch {
	case s.detectors():
		return errors.New("limits, duplicates and clock_skew are settings of the analyzers")
	case scope == ScopeCluster && s.overrides():
		return errors.New("receivers and destinations are overrides of one ingestor, not cluster-wide settings")
	case scope == ScopeInstance && s.ingestorWide():
		return errors.New("response_mode, processors and sampling are cluster-wide settings")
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
	cluster.applyWide(c)
	if err := applyOverrides(c, instance); err != nil {
		return nil, err
	}
	for _, s := range []DesiredSettings{cluster, instance} {
		s.applyDetectors(c)
		s.applyTo(c)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c, nil
}

// applyWide sets the cluster-wide settings of the ingestors.
func (s DesiredSettings) applyWide(c *Config) {
	if s.ResponseMode != nil {
		c.ResponseMode = *s.ResponseMode
	}
	if s.Processors != nil {
		c.Processors = slices.Clone(*s.Processors)
	}
	if s.Sampling != nil {
		c.Sampling = *s.Sampling
	}
}

// Published is a copy of c, the config of Main, with the settings that
// Main published for the ingestors and the analyzers. The own logs and
// metrics are the ones of Main.
func (c *Config) Published(settings ...DesiredSettings) *Config {
	out := *c
	for _, s := range settings {
		s.applyWide(&out)
		s.applyDetectors(&out)
		if s.ServiceAttributes != nil {
			out.ServiceAttributes = *s.ServiceAttributes
		}
	}
	return &out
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

// Same tells whether two settings are the same in the config file. An
// empty list or map is the same as none: a clone has the empty form, and
// a live destination or listener must not restart for that.
func Same[T any](a, b T) bool {
	x, errX := yaml.Marshal(a)
	y, errY := yaml.Marshal(b)
	return errX == nil && errY == nil && bytes.Equal(x, y)
}

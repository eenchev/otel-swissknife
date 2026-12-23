package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Remote is a config that an OpAMP server sends to this program: sections
// of the config file (docs/opamp-client.md). The sections are a closed
// list. The addresses, the credentials, the TLS settings, the storage and
// the topology come only from the config file: the OpAMP server must not
// be able to send the telemetry to another place.
type Remote struct {
	ResponseMode      *string          `yaml:"response_mode"`
	ServiceAttributes *[]string        `yaml:"service_attributes"`
	Processors        *[]Processor     `yaml:"processors"`
	Sampling          *Sampling        `yaml:"sampling"`
	Limits            *Limits          `yaml:"limits"`
	Duplicates        *Duplicates      `yaml:"duplicates"`
	ClockSkew         *ClockSkew       `yaml:"clock_skew"`
	Telemetry         *RemoteTelemetry `yaml:"telemetry"`
}

// RemoteTelemetry are the fields of the telemetry section that a remote
// config can set. The export targets stay as the config file has them.
type RemoteTelemetry struct {
	Logs struct {
		Level  *string      `yaml:"level"`
		Format *string      `yaml:"format"`
		OTLP   RemoteExport `yaml:"otlp"`
	} `yaml:"logs"`
	Metrics struct {
		Groups   *map[string]bool `yaml:"groups"`
		Interval *Duration        `yaml:"interval"`
		OTLP     RemoteExport     `yaml:"otlp"`
	} `yaml:"metrics"`
}

// RemoteExport is the part of an export target that a remote config can
// set.
type RemoteExport struct {
	Enabled *bool `yaml:"enabled"`
}

// remoteSection is one section that a remote config can set.
type remoteSection struct {
	name string
	// ingestor and analyzer tell which roles use the section.
	ingestor, analyzer bool
	has                func(*DesiredSettings) bool
	// copy sets the section of dst to the one of src, also when src has none.
	copy func(dst, src *DesiredSettings)
	// restore sets the section of dst to the one of src.
	restore func(dst, src *Config)
}

func sectionOf[T any](name string, ingestor, analyzer bool, field func(*DesiredSettings) **T,
	restore func(dst, src *Config),
) remoteSection {
	return remoteSection{
		name: name, ingestor: ingestor, analyzer: analyzer, restore: restore,
		has:  func(d *DesiredSettings) bool { return *field(d) != nil },
		copy: func(dst, src *DesiredSettings) { *field(dst) = *field(src) },
	}
}

// telemetrySection is one section of the config file and two fields of
// DesiredSettings: the metric groups are a field of their own there.
var telemetrySection = remoteSection{
	name: "telemetry", ingestor: true, analyzer: true,
	has: func(d *DesiredSettings) bool { return d.Telemetry != nil || d.SelfMetrics != nil },
	copy: func(dst, src *DesiredSettings) {
		dst.Telemetry, dst.SelfMetrics = src.Telemetry, src.SelfMetrics
	},
	restore: func(dst, src *Config) {
		to, from := &dst.Telemetry, &src.Telemetry
		to.Logs.Level, to.Logs.Format = from.Logs.Level, from.Logs.Format
		to.Metrics.Interval, to.Metrics.SelfMetrics = from.Metrics.Interval, from.Metrics.SelfMetrics
		to.SetExports(from.LogsExport(), from.MetricsExport())
	},
}

// SectionOf is the section of the config file with a field of
// DesiredSettings. The names are the same, but the metric groups
// (self_metrics) are in the section telemetry.
func SectionOf(field string) string {
	if field == "self_metrics" {
		return telemetrySection.name
	}
	return field
}

// remoteSections are the sections of a remote config, with the names of
// the config file.
var remoteSections = []remoteSection{
	sectionOf("response_mode", true, false, func(d *DesiredSettings) **string { return &d.ResponseMode },
		func(dst, src *Config) { dst.ResponseMode = src.ResponseMode }),
	sectionOf("service_attributes", true, true, func(d *DesiredSettings) **[]string { return &d.ServiceAttributes },
		func(dst, src *Config) { dst.ServiceAttributes = src.ServiceAttributes }),
	sectionOf("processors", true, false, func(d *DesiredSettings) **[]Processor { return &d.Processors },
		func(dst, src *Config) { dst.Processors = src.Processors }),
	sectionOf("sampling", true, false, func(d *DesiredSettings) **Sampling { return &d.Sampling },
		func(dst, src *Config) { dst.Sampling = src.Sampling }),
	sectionOf("limits", false, true, func(d *DesiredSettings) **Limits { return &d.Limits },
		func(dst, src *Config) { dst.Limits = src.Limits }),
	sectionOf("duplicates", false, true, func(d *DesiredSettings) **Duplicates { return &d.Duplicates },
		func(dst, src *Config) { dst.Duplicates = src.Duplicates }),
	sectionOf("clock_skew", false, true, func(d *DesiredSettings) **ClockSkew { return &d.ClockSkew },
		func(dst, src *Config) { dst.ClockSkew = src.ClockSkew }),
	telemetrySection,
}

// RemoteSections are the names of the sections that a remote config can
// set.
func RemoteSections() []string {
	out := make([]string, len(remoteSections))
	for i, s := range remoteSections {
		out[i] = s.name
	}
	return out
}

// maxRemote is the largest remote config.
const maxRemote = 1 << 20

// ParseRemote reads a remote config: YAML with only the sections of
// Remote. Empty text has no section. It gives a clear reason for a
// Collector config, for a section that stays in the config file and for a
// reference such as ${env:NAME}: the program does not expand it, because
// the OpAMP server could then read the environment and the files.
func ParseRemote(text []byte) (DesiredSettings, error) {
	if len(text) > maxRemote {
		return DesiredSettings{}, fmt.Errorf("the config has more than %d bytes", maxRemote)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(text, &doc); err != nil {
		return DesiredSettings{}, err
	}
	if len(doc.Content) == 0 || isEmpty(doc.Content[0]) {
		return DesiredSettings{}, nil
	}
	if err := checkRemote(doc.Content[0]); err != nil {
		return DesiredSettings{}, err
	}
	b, err := yaml.Marshal(&doc)
	if err != nil {
		return DesiredSettings{}, err
	}
	var r Remote
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&r); err != nil && !errors.Is(err, io.EOF) {
		return DesiredSettings{}, plainError(err)
	}
	return r.settings(), nil
}

// collectorSections are only in the config of a Collector.
var collectorSections = []string{"service", "exporters", "extensions", "connectors"}

// checkRemote checks the sections of a remote config, and the references
// in its values.
func checkRemote(root *yaml.Node) error {
	if root.Kind != yaml.MappingNode {
		return errors.New("the config is not a YAML mapping")
	}
	var locked []string
	for i := 0; i+1 < len(root.Content); i += 2 {
		name, v := root.Content[i].Value, root.Content[i+1]
		if slices.Contains(collectorSections, name) || (name == "processors" && v.Kind == yaml.MappingNode) {
			return fmt.Errorf("this is the config of an OpenTelemetry Collector (%q): send the sections of the "+
				"otel-swissknife config file (%s)", name, strings.Join(RemoteSections(), ", "))
		}
		if !slices.Contains(RemoteSections(), name) {
			locked = append(locked, name)
		}
	}
	if len(locked) > 0 {
		return fmt.Errorf("a remote config cannot set %s: only the config file can (a remote config can set %s)",
			strings.Join(locked, ", "), strings.Join(RemoteSections(), ", "))
	}
	return unescapeRefs(root)
}

// remoteRef is a reference that the config file would expand.
var remoteRef = regexp.MustCompile(`\$?\$\{[^}]+\}`)

// unescapeRefs refuses the references, and reads the escape $${...} as the
// text ${...}, as the config file does.
func unescapeRefs(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		var err error
		n.Value = remoteRef.ReplaceAllStringFunc(n.Value, func(m string) string {
			if strings.HasPrefix(m, "$$") {
				return m[1:]
			}
			err = fmt.Errorf("line %d: a remote config cannot have references such as %s (write $%s for this text)",
				n.Line, m, m)
			return m
		})
		return err
	}
	for _, c := range n.Content {
		if err := unescapeRefs(c); err != nil {
			return err
		}
	}
	return nil
}

func (r Remote) settings() DesiredSettings {
	d := DesiredSettings{
		ResponseMode: r.ResponseMode, Processors: r.Processors, Sampling: r.Sampling,
		Limits: r.Limits, Duplicates: r.Duplicates, ClockSkew: r.ClockSkew,
	}
	d.ServiceAttributes = r.ServiceAttributes
	if t := r.Telemetry; t != nil {
		if g := t.Metrics.Groups; g != nil {
			d.SelfMetrics = &SelfMetrics{Groups: *g}
		}
		tuning := TelemetryTuning{
			LogLevel: t.Logs.Level, LogFormat: t.Logs.Format, LogsExport: t.Logs.OTLP.Enabled,
			MetricsExport: t.Metrics.OTLP.Enabled, MetricsInterval: t.Metrics.Interval,
		}
		if tuning != (TelemetryTuning{}) || d.SelfMetrics == nil {
			d.Telemetry = &tuning
		}
	}
	return d
}

// Sections are the names of the remote sections that s sets.
func (s DesiredSettings) Sections() []string {
	out := []string{}
	for _, r := range remoteSections {
		if r.has(&s) {
			out = append(out, r.name)
		}
	}
	return out
}

// Overlay is s with the sections of next that role uses. The sections in
// drop that next does not set go away.
func (s DesiredSettings) Overlay(role string, next DesiredSettings, drop []string) DesiredSettings {
	for _, r := range remoteSections {
		if (role == RoleIngestor && !r.ingestor) || (role == RoleAnalyzer && !r.analyzer) {
			continue
		}
		if r.has(&next) || slices.Contains(drop, r.name) {
			r.copy(&s, &next)
		}
	}
	return s
}

// Restored is a copy of c in which the sections with these names are as in
// file.
func (c *Config) Restored(file *Config, sections []string) *Config {
	out := *c
	for _, r := range remoteSections {
		if slices.Contains(sections, r.name) {
			r.restore(&out, file)
		}
	}
	return &out
}

package config

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

const remoteText = `
response_mode: async
service_attributes: [app.name]
processors:
  - name: env
    type: transform
    signal: traces
    statements: ['set(attributes["env"], "$${not:a_ref}")']
sampling: {head: {sampling_percentage: 50}}
limits: {max_attributes: 5}
duplicates: {window: 1m}
clock_skew: {future_tolerance: 2s}
telemetry:
  logs: {level: debug, otlp: {enabled: false}}
  metrics: {interval: 20s, groups: {api: true}}
`

func TestParseRemote(t *testing.T) {
	d, err := ParseRemote([]byte(remoteText))
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Sections(); !reflect.DeepEqual(got, RemoteSections()) {
		t.Errorf("sections %v, want all: %v", got, RemoteSections())
	}
	if got := (*d.Processors)[0].Statements[0]; got != `set(attributes["env"], "${not:a_ref}")` {
		t.Errorf("escaped text: %s", got)
	}
	tel := d.Telemetry
	if *tel.LogLevel != "debug" || *tel.LogsExport || tel.MetricsExport != nil || tel.MetricsInterval.D() != 20*time.Second {
		t.Errorf("telemetry %+v", tel)
	}
	base := Default()
	base.Telemetry.Logs.OTLP = &Destination{Endpoint: "c:4317"}
	c, err := ApplyDesired(base, RoleStandalone, d, DesiredSettings{})
	if err != nil {
		t.Fatal(err)
	}
	if c.ResponseMode != "async" || c.Limits.MaxAttributes != 5 || len(c.Processors) != 1 || !c.Telemetry.Logs.OTLP.Disabled {
		t.Errorf("applied: %+v", c)
	}
	for _, empty := range []string{"", "# only a comment\n", "null", "{}"} {
		if d, err := ParseRemote([]byte(empty)); err != nil || len(d.Sections()) != 0 {
			t.Errorf("%q: %v %v", empty, d.Sections(), err)
		}
	}
}

func TestParseRemoteRefuses(t *testing.T) {
	for name, c := range map[string]struct{ text, want string }{
		"collector":       {"receivers: {otlp: {}}\nexporters: {debug: {}}\nservice: {}\n", "OpenTelemetry Collector"},
		"collector chain": {"processors:\n  batch: {}\n", "OpenTelemetry Collector"},
		"destinations":    {"destinations: []\nresponse_mode: async\n", "cannot set destinations: only the config file"},
		"opamp":           {"opamp: {client: {endpoint: 'ws://x'}}\n", "cannot set opamp"},
		"export target":   {"telemetry: {logs: {otlp: {endpoint: http://x}}}\n", `unknown key "endpoint"`},
		"env reference":   {"service_attributes: ['${env:HOME}']\n", "line 1: a remote config cannot have references such as ${env:HOME}"},
		"file reference":  {"processors:\n  - name: ${file:/etc/hostname}\n", "references"},
		"unknown field":   {"limits: {max_magic: 1}\n", "max_magic"},
		"no mapping":      {"- a\n", "not a YAML mapping"},
		"not YAML":        {"a: [", "yaml"},
		"too large":       {strings.Repeat("#", maxRemote+1), "more than"},
		"key reference":   {"processors: [{'${env:A}': x}]", "references"},
	} {
		if _, err := ParseRemote([]byte(c.text)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

// A role gets only its sections; a section that the new config does not
// have goes away only when the OpAMP server managed it before.
func TestOverlay(t *testing.T) {
	d, err := ParseRemote([]byte("response_mode: async\nlimits: {max_attributes: 5}\ntelemetry: {metrics: {groups: {api: true}}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	ing, an := DesiredSettings{}.Overlay(RoleIngestor, d, nil), DesiredSettings{}.Overlay(RoleAnalyzer, d, nil)
	if got := strings.Join(ing.Sections(), " "); got != "response_mode telemetry" {
		t.Errorf("ingestor: %s", got)
	}
	if got := strings.Join(an.Sections(), " "); got != "limits telemetry" {
		t.Errorf("analyzer: %s", got)
	}
	ing.Processors = &[]Processor{}
	next := ing.Overlay(RoleIngestor, DesiredSettings{}, []string{"response_mode"})
	if got := strings.Join(next.Sections(), " "); got != "processors telemetry" {
		t.Errorf("after a drop: %s", got)
	}
}

func TestRestored(t *testing.T) {
	file := Default()
	file.ServiceAttributes = []string{"file"}
	d, err := ParseRemote([]byte(remoteText))
	if err != nil {
		t.Fatal(err)
	}
	live, err := ApplyDesired(file, RoleStandalone, d, DesiredSettings{})
	if err != nil {
		t.Fatal(err)
	}
	live.Destinations = []Destination{{Name: "new"}}
	back := live.Restored(file, RemoteSections())
	if len(back.Destinations) != 1 || len(live.Processors) != 1 {
		t.Error("a section that is not managed changed, or the source changed")
	}
	if back.ResponseMode != file.ResponseMode || back.ServiceAttributes[0] != "file" || len(back.Processors) != 0 ||
		back.Limits != file.Limits || back.Telemetry.Logs.Level != file.Telemetry.Logs.Level {
		t.Errorf("restored %+v", back)
	}
	if p := file.Published(d); p.Limits.MaxAttributes != 5 || p.ServiceAttributes[0] != "app.name" || p.Telemetry.Metrics.Enabled("api") {
		t.Errorf("published %+v", p)
	}
}

package config

import (
	"strings"
	"testing"
	"time"
)

func desiredBase(t *testing.T) *Config {
	t.Helper()
	cfg, err := parse([]byte(`
receivers:
  grpc: { listen: "127.0.0.1:0" }
  http: { listen: "127.0.0.1:0" }
destinations:
  - name: a
    endpoint: http://a:4318
    protocol: http/protobuf
    headers: { authorization: "Bearer secret" }
  - name: b
    type: blackhole
telemetry:
  logs: { otlp: { endpoint: c:4317 } }
  metrics: { otlp: { endpoint: c:4317 } }
`))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func ptr[T any](v T) *T { return &v }

func TestApplyDesired(t *testing.T) {
	base := desiredBase(t)
	cl := DesiredSettings{
		ResponseMode: ptr(ModeAsync),
		Processors:   &[]Processor{{Name: "p", Type: "transform", Signal: "traces", Statements: []string{`set(name, "x")`}}},
	}
	own := DesiredSettings{
		Receivers: map[string]ReceiverTuning{"http": {Disabled: new(Disabled(true))}},
		Destinations: map[string]DestinationTuning{
			"a": {Timeout: ptr(Duration(3 * time.Second)), Faults: &Faults{ErrorPercent: 10}},
			"b": {Disabled: ptr(Disabled(true))},
		},
	}
	got, err := ApplyDesired(base, RoleIngestor, cl, own)
	if err != nil {
		t.Fatal(err)
	}
	if got.ResponseMode != ModeAsync || len(got.Processors) != 1 || !got.Receivers.HTTP.Disabled {
		t.Errorf("cluster settings: %+v", got)
	}
	a, b := got.Destinations[0], got.Destinations[1]
	if a.Timeout.D() != 3*time.Second || a.Faults == nil || a.Faults.ErrorPercent != 10 || !b.Disabled {
		t.Errorf("overrides: %+v %+v", a, b)
	}
	// The locked fields stay, credentials too; base does not change.
	if a.Endpoint != "http://a:4318" || a.Headers["authorization"] != "Bearer secret" {
		t.Errorf("locked fields: %+v", a)
	}
	if base.ResponseMode != ModePrimary || base.Receivers.HTTP.Disabled || base.Destinations[0].Faults != nil {
		t.Errorf("base changed: %+v", base)
	}
}

// The own settings are for all roles: an override wins field by field.
func TestApplyDesiredOwnSettings(t *testing.T) {
	cl := DesiredSettings{OwnSettings: OwnSettings{
		ServiceAttributes: &[]string{"app"},
		SelfMetrics:       &SelfMetrics{Groups: map[string]bool{"runtime": false}},
		Telemetry:         &TelemetryTuning{LogLevel: ptr("debug"), LogsExport: ptr(false)},
	}}
	own := DesiredSettings{OwnSettings: OwnSettings{
		SelfMetrics: &SelfMetrics{},
		Telemetry: ptr(TelemetryTuning{LogLevel: ptr("warn"), MetricsExport: ptr(false)}.Merge(
			TelemetryTuning{LogFormat: ptr("json"), MetricsExport: ptr(true), MetricsInterval: ptr(Duration(time.Minute))})),
	}}
	for _, role := range []string{RoleIngestor, RoleAnalyzer} {
		got, err := ApplyDesired(desiredBase(t), role, cl, own)
		if err != nil {
			t.Fatal(err)
		}
		l, m := got.Telemetry.Logs, got.Telemetry.Metrics
		if l.Level != "warn" || l.Format != "json" || !l.OTLP.Disabled || m.OTLP.Disabled || m.Interval.D() != time.Minute {
			t.Errorf("%s: telemetry %+v %+v", role, l, m)
		}
		if len(got.ServiceAttributes) != 1 || len(got.Telemetry.Metrics.Groups) != 0 {
			t.Errorf("%s: %v %v", role, got.ServiceAttributes, got.Telemetry.Metrics.SelfMetrics)
		}
		if _, err := ApplyDesired(desiredBase(t), role, DesiredSettings{}, cl); err == nil {
			t.Errorf("%s: service_attributes as an override", role)
		}
		bad := DesiredSettings{OwnSettings: OwnSettings{Telemetry: &TelemetryTuning{LogLevel: ptr("loud")}}}
		if _, err := ApplyDesired(desiredBase(t), role, bad, DesiredSettings{}); err == nil {
			t.Errorf("%s: a bad log level", role)
		}
	}
}

func TestApplyDesiredRefuses(t *testing.T) {
	base := desiredBase(t)
	for name, c := range map[string]struct {
		cl, own DesiredSettings
		want    string
	}{
		"receivers cluster-wide": {
			cl: DesiredSettings{Receivers: map[string]ReceiverTuning{"http": {}}}, want: "overrides of one ingestor",
		},
		"sampling as override": {own: DesiredSettings{Sampling: &Sampling{}}, want: "cluster-wide"},
		"unknown destination": {
			own: DesiredSettings{Destinations: map[string]DestinationTuning{"x": {}}}, want: `"x" is not a destination`,
		},
		"unknown receiver": {
			own: DesiredSettings{Receivers: map[string]ReceiverTuning{"arrow": {}}}, want: `"arrow" is not a receiver`,
		},
		"bad faults": {
			own:  DesiredSettings{Destinations: map[string]DestinationTuning{"a": {Faults: &Faults{ErrorPercent: 300}}}},
			want: "between 0 and 100",
		},
		"bad response mode": {cl: DesiredSettings{ResponseMode: ptr("fast")}, want: "response_mode"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ApplyDesired(base, RoleIngestor, c.cl, c.own)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err %v, want %q", err, c.want)
			}
		})
	}
	if err := (DesiredSettings{}).Check("other"); err == nil {
		t.Error("unknown scope")
	}
}

func TestDesiredFlags(t *testing.T) {
	if !(DesiredSettings{}).Empty() || (DesiredSettings{ResponseMode: ptr("async")}).Empty() {
		t.Error("Empty")
	}
	tuning := DesiredSettings{Destinations: map[string]DestinationTuning{"a": {Timeout: ptr(Duration(time.Second))}}}
	if tuning.Disruptive() {
		t.Error("tuning is not disruptive")
	}
	for _, s := range []DesiredSettings{
		{Receivers: map[string]ReceiverTuning{"http": {}}},
		{Destinations: map[string]DestinationTuning{"a": {Disabled: ptr(Disabled(false))}}},
		{Destinations: map[string]DestinationTuning{"a": {Faults: &Faults{}}}},
		{Blackholes: map[string]DestinationTuning{"a": {Primary: ptr(true)}}},
	} {
		if !s.Disruptive() {
			t.Errorf("%+v is disruptive", s)
		}
	}
	if err := CheckTuning("a", DestinationTuning{Faults: &Faults{Latency: -1}}); err == nil {
		t.Error("CheckTuning")
	}
	if err := CheckTuning("a", DestinationTuning{Batch: &Batch{}}); err != nil {
		t.Error(err)
	}
}

func TestApplyDesiredAnalyzer(t *testing.T) {
	base := Default()
	cl := DesiredSettings{Limits: &Limits{MaxAttributes: 5}, Duplicates: &Duplicates{Window: Duration(time.Minute)}}
	own := DesiredSettings{Limits: &Limits{MaxAttributes: 7}, ClockSkew: &ClockSkew{MaxDelay: Duration(time.Hour)}}
	got, err := ApplyDesired(base, RoleAnalyzer, cl, own)
	if err != nil {
		t.Fatal(err)
	}
	// The override of one analyzer goes on top of the cluster-wide value.
	if got.Limits.MaxAttributes != 7 || got.Duplicates.Window.D() != time.Minute || got.ClockSkew.MaxDelay.D() != time.Hour {
		t.Errorf("analyzer settings: %+v %+v %+v", got.Limits, got.Duplicates, got.ClockSkew)
	}
	if base.Limits.MaxAttributes != 0 {
		t.Error("base changed")
	}
	for name, c := range map[string]struct {
		role    string
		cl, own DesiredSettings
		want    string
	}{
		"ingestor field": {RoleAnalyzer, DesiredSettings{ResponseMode: ptr(ModeAsync)}, DesiredSettings{}, "only limits"},
		"receivers":      {RoleAnalyzer, DesiredSettings{}, DesiredSettings{Receivers: map[string]ReceiverTuning{"http": {}}}, "only limits"},
		"limits on ingestors": {
			RoleIngestor, DesiredSettings{Limits: &Limits{}}, DesiredSettings{}, "settings of the analyzers",
		},
		"bad limits": {RoleAnalyzer, DesiredSettings{Limits: &Limits{MaxAttributes: -1}}, DesiredSettings{}, "limits.max_attributes"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ApplyDesired(base, c.role, c.cl, c.own)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err %v, want %q", err, c.want)
			}
		})
	}
	if (DesiredSettings{ClockSkew: &ClockSkew{}}).Empty() {
		t.Error("detector settings are not empty")
	}
}

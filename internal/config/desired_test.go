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
		Receivers: map[string]ReceiverSwitch{"http": {Disabled: true}},
		Destinations: map[string]DestinationTuning{
			"a": {Timeout: ptr(Duration(3 * time.Second)), Faults: &Faults{ErrorPercent: 10}},
			"b": {Disabled: ptr(true)},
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

func TestApplyDesiredRefuses(t *testing.T) {
	base := desiredBase(t)
	for name, c := range map[string]struct {
		cl, own DesiredSettings
		want    string
	}{
		"receivers cluster-wide": {
			cl: DesiredSettings{Receivers: map[string]ReceiverSwitch{"http": {}}}, want: "overrides of one ingestor",
		},
		"sampling as override": {own: DesiredSettings{Sampling: &Sampling{}}, want: "cluster-wide"},
		"unknown destination": {
			own: DesiredSettings{Destinations: map[string]DestinationTuning{"x": {}}}, want: `"x" is not a destination`,
		},
		"unknown receiver": {
			own: DesiredSettings{Receivers: map[string]ReceiverSwitch{"arrow": {}}}, want: `"arrow" is not a receiver`,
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
		{Receivers: map[string]ReceiverSwitch{"http": {}}},
		{Destinations: map[string]DestinationTuning{"a": {Disabled: ptr(false)}}},
		{Destinations: map[string]DestinationTuning{"a": {Faults: &Faults{}}}},
	} {
		if !s.Disruptive() {
			t.Errorf("%+v is disruptive", s)
		}
	}
	if err := CheckTuning("a", DestinationTuning{Faults: &Faults{Latency: -1}}); err == nil {
		t.Error("CheckTuning")
	}
	if err := CheckTuning("a", DestinationTuning{Batch: &Batch{Enabled: true}}); err != nil {
		t.Error(err)
	}
}

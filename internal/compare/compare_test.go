package compare

import (
	"context"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// tail captures n spans and gives an Items func for the live tail.
func tail(t *testing.T, n int) Items {
	t.Helper()
	m := capture.NewManager(1000, "")
	for i := range n {
		req := flow.NewRequest(model.Traces, "grpc", "", "", 0, 1)
		model.WalkTraces(testutil.Traces("svc", testutil.Span(1, byte(i+1), 0, "s", 0, 1, false)), func(v *model.View) {
			m.Offer(v, req)
		})
	}
	return m.Items
}

func dests(ds ...config.Destination) Configs {
	return func(name string) (config.Destination, bool) {
		for _, d := range ds {
			if d.Name == name {
				if err := d.Normalize(); err != nil {
					panic(err)
				}
				return d, true
			}
		}
		return config.Destination{}, false
	}
}

func hole(name string, f *config.Faults) config.Destination {
	return config.Destination{Name: name, Type: config.TypeBlackhole, Faults: f}
}

func TestRun(t *testing.T) {
	configs := dests(
		hole("ok", nil),
		hole("partial", &config.Faults{PartialPercent: 100, PartialRejected: 2}),
		hole("down", &config.Faults{ErrorPercent: 100, ErrorCode: "unavailable"}),
	)
	spec := Spec{Capture: capture.TailID(model.Traces), Destinations: []string{"ok", "partial", "down"}, BatchSize: 4}
	res, err := Run(t.Context(), spec, tail(t, 10), configs)
	if err != nil {
		t.Fatal(err)
	}
	if res.Signal != model.Traces || res.Items != 10 || res.Requests != 3 || res.Skipped != 0 {
		t.Fatalf("result %+v", res)
	}
	ok, partial, down := res.Destinations[0], res.Destinations[1], res.Destinations[2]
	if ok.OK != 3 || ok.Accepted != 10 || ok.Rejected != 0 || ok.Failed != 0 {
		t.Errorf("ok %+v", ok)
	}
	if partial.Partial != 3 || partial.Rejected != 6 || partial.Accepted != 4 {
		t.Errorf("partial %+v", partial)
	}
	if down.Failed != 3 || down.Rejected != 10 || len(down.Errors) != 1 || len(down.Codes) != 1 {
		t.Errorf("down %+v", down)
	}
	all := strings.Join(res.Differences, "\n")
	for _, want := range []string{"ok accepted 10 items, partial accepted 4.", "ok failed 0 requests, down failed 3.", "Only down:"} {
		if !strings.Contains(all, want) {
			t.Errorf("differences %q: no %q", all, want)
		}
	}
}

func TestRunLimit(t *testing.T) {
	configs := dests(hole("a", nil), hole("b", nil))
	spec := Spec{Capture: capture.TailID(model.Traces), Destinations: []string{"a", "b"}, Limit: 3}
	res, err := Run(t.Context(), spec, tail(t, 5), configs)
	if err != nil {
		t.Fatal(err)
	}
	if res.Items != 3 || res.Skipped != 2 || res.Requests != 1 || len(res.Differences) != 0 {
		t.Errorf("result %+v", res)
	}
}

func TestRunErrors(t *testing.T) {
	configs := dests(hole("a", nil), hole("b", nil),
		config.Destination{Name: "logs", Type: config.TypeBlackhole, Signals: []model.Signal{model.Logs}})
	id := capture.TailID(model.Traces)
	cases := map[string]Spec{
		"capture is required":  {Destinations: []string{"a", "b"}},
		"give 2 to 8":          {Capture: id, Destinations: []string{"a"}},
		"twice":                {Capture: id, Destinations: []string{"a", "a"}},
		"unknown destination":  {Capture: id, Destinations: []string{"a", "x"}},
		"limit must be":        {Capture: id, Destinations: []string{"a", "b"}, Limit: MaxLimit + 1},
		"batch_size must be":   {Capture: id, Destinations: []string{"a", "b"}, BatchSize: -1},
		"does not take traces": {Capture: id, Destinations: []string{"a", "logs"}},
		"has no items":         {Capture: capture.TailID(model.Logs), Destinations: []string{"a", "b"}},
		"not found":            {Capture: "nope", Destinations: []string{"a", "b"}},
	}
	items := tail(t, 1)
	for want, spec := range cases {
		_, err := Run(t.Context(), spec, items, configs)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v", want, err)
		}
	}
}

func TestSendNoClient(t *testing.T) {
	d := send(t.Context(), config.Destination{Name: "bad", Protocol: "nope"}, model.Traces, []request{{items: 1}})
	if d.Failed != 1 || len(d.Errors) != 1 {
		t.Errorf("dest %+v", d)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c := config.Destination{Name: "a", Type: config.TypeBlackhole}
	if err := c.Normalize(); err != nil {
		t.Fatal(err)
	}
	d = send(ctx, c, model.Traces, []request{{items: 1}, {items: 1}})
	if d.Failed != 2 || d.Errors[0].Count != 2 {
		t.Errorf("dest %+v", d)
	}
}

func TestCodeAndLatency(t *testing.T) {
	if c := code(forwarder.Outcome{HTTPStatus: 503}); c != "503" {
		t.Errorf("code %q", c)
	}
	if c := code(forwarder.Outcome{Result: flow.Result{State: flow.StateError}}); c != flow.StateError {
		t.Errorf("code %q", c)
	}
	if l := latency([]float64{3, 1, 2}); l != (Latency{Avg: 2, P50: 2, Max: 3}) {
		t.Errorf("latency %+v", l)
	}
	if times(1) != "1 time" || times(3) != "3 times" {
		t.Error("times")
	}
	if l := latency(nil); l != (Latency{}) {
		t.Errorf("latency %+v", l)
	}
}

func TestDifferences(t *testing.T) {
	if d := differences([]Dest{{Name: "a"}}); len(d) != 0 {
		t.Errorf("differences %v", d)
	}
	ds := []Dest{
		{Name: "fast", Latency: Latency{P50: 10}, Codes: []Count{{Value: "OK"}}},
		{Name: "slow", Latency: Latency{P50: 200}, Codes: []Count{{Value: "OK"}}},
	}
	d := differences(ds)
	if len(d) != 1 || !strings.Contains(d[0], "slow is slower") {
		t.Errorf("differences %v", d)
	}
}

// An error that some of the destinations have is one difference, with all
// their names.
func TestDifferencesSharedError(t *testing.T) {
	bad := []Count{{Value: "no auth", Count: 2}}
	d := differences([]Dest{{Name: "a", Errors: bad}, {Name: "b"}, {Name: "c", Errors: bad}})
	if len(d) != 1 || !strings.HasPrefix(d[0], "Only a, c: no auth (") || !strings.Contains(d[0], "4") {
		t.Errorf("differences %v", d)
	}
}

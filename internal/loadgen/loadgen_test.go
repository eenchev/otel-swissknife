package loadgen

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/jobs"
	"github.com/eenchev/otel-swissknife/internal/model"
)

const logsJSON = `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"timeUnixNano":"{{now}}","body":{"stringValue":"n{{seq}}"}}]}]}]}`

// A request that cannot be built stops the run as failed; send errors are
// counted.
func TestDrive(t *testing.T) {
	spec := Spec{SendRequest: compose.SendRequest{Signal: model.Logs, OTLP: logsJSON}, Rate: 1000, Requests: 5, Workers: 2}
	r := run{jobs.NewRun("1", Status{}, nil)}
	var calls atomic.Int32
	r.drive(context.Background(), spec, compose.SyncQueue(func(context.Context, proto.Message, []byte, int) error {
		calls.Add(1)
		return errors.New("refused")
	}))
	if st := r.Status(); st.State != StateDone || st.Sent != 5 || st.Errors != 5 || st.Error != "refused" || calls.Load() != 5 {
		t.Errorf("status %+v", st)
	}
	spec.OTLP = `{"resourceLogs": 1}`
	r = run{jobs.NewRun("2", Status{}, nil)}
	r.drive(context.Background(), spec, compose.SyncQueue(func(context.Context, proto.Message, []byte, int) error { return nil }))
	if st := r.Status(); st.State != StateFailed || st.Error == "" {
		t.Errorf("bad request: %+v", st)
	}
}

func TestNormalize(t *testing.T) {
	s := Spec{SendRequest: compose.SendRequest{
		Signal: model.Logs, OTLP: logsJSON, Route: "proxy",
		Target: compose.Target{Destination: "x"},
	}, Rate: 5}
	if err := s.normalize(); err != nil {
		t.Fatal(err)
	}
	if s.Workers != defaultWorkers || s.DurationS != defaultSeconds || s.Target.Destination != "" || s.Origin != "loadgen" {
		t.Errorf("spec %+v", s)
	}
	s.DurationS = 1e300 // more than a time.Duration can hold
	if err := s.normalize(); err == nil {
		t.Error("a duration over the limit was accepted")
	}
}

func TestManagerClose(t *testing.T) {
	m := &Manager{}
	ctx, cancel := context.WithCancel(context.Background())
	m.runs.Start(cancel, func(id string) Status { return Status{ID: id, State: StateRunning} },
		func(*jobs.Run[Status]) { <-ctx.Done() })
	m.Close()
	if ctx.Err() == nil {
		t.Error("Close does not stop the runs")
	}
}

// Custom steps need the direct route, and a chain that drops every item
// stops the run before it starts.
func TestNormalizeSteps(t *testing.T) {
	dropAll := []config.Processor{{Type: "filter", Signal: "logs", Conditions: []string{"1 == 1"}}}
	s := Spec{SendRequest: compose.SendRequest{
		Signal: model.Logs, OTLP: logsJSON, Route: "proxy", Processors: dropAll,
	}, Rate: 5}
	if err := s.normalize(); err == nil {
		t.Error("custom steps accepted on the proxy route")
	}
	s.Route, s.Target = "direct", compose.Target{Destination: "x"}
	if err := s.normalize(); !errors.Is(err, compose.ErrAllDropped) {
		t.Errorf("drop all: %v", err)
	}
}

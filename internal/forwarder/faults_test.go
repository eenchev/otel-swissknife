package forwarder

import (
	"context"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
)

type countSender struct{ n int }

func (c *countSender) send(context.Context, *Payload) Outcome {
	c.n++
	return Outcome{Result: flow.Result{State: flow.StateOK}}
}

func (*countSender) close() error { return nil }

// The roll decides each fault: below the percentage it fires.
func TestFaultPercentages(t *testing.T) {
	next := &countSender{}
	rolls := []float64{10, 50, 90}
	i := 0
	s := &faultSender{next: next, f: config.Faults{ErrorPercent: 30, ErrorCode: "internal"}, roll: func() float64 {
		r := rolls[i%len(rolls)]
		i++
		return r
	}}
	var errs int
	for range 3 {
		if out := s.send(context.Background(), &Payload{Items: 1}); out.State == flow.StateError {
			errs++
			if out.Retryable || out.Code != "Internal" {
				t.Errorf("injected internal error %+v", out)
			}
		}
	}
	if errs != 1 || next.n != 2 {
		t.Errorf("errors %d, real sends %d; want 1 and 2", errs, next.n)
	}
	if c := s.counts(); c.Errors != 1 || c.Timeouts != 0 || c.Partials != 0 {
		t.Errorf("counts %+v", c)
	}
}

func TestNoFaultsNoWrapper(t *testing.T) {
	s, err := newSender(context.Background(), config.Destination{Type: config.TypeBlackhole, Faults: &config.Faults{Disabled: true, ErrorPercent: 50}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.(*faultSender); ok {
		t.Error("disabled faults wrapped the sender")
	}
}

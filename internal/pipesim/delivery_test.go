package pipesim

import (
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
)

func ms(n int) config.Duration { return config.Duration(time.Duration(n) * time.Millisecond) }

func on() *bool { v := true; return &v }

// withResult gives each traces request the live answer of "main".
func withResult(in []Input, res flow.Result) []Input {
	for i := range in {
		if in[i].Signal == model.Traces {
			in[i].Results = map[string]flow.Result{"main": res}
		}
	}
	return in
}

func runOne(t *testing.T, d config.Destination, in []Input) Destination {
	t.Helper()
	rep, err := Run(Pipeline{Destinations: []config.Destination{d}}, in)
	if err != nil {
		t.Fatal(err)
	}
	return rep.Destinations[0]
}

// Without answers in the capture, every send is OK at once.
func TestDeliveryNoAnswers(t *testing.T) {
	got := runOne(t, grpcDest("main", model.Traces), inputs())
	if got.Delivery.Answers != "none" || got.Delivery.Attempts != 8 || got.Delivery.Failed != 0 || got.Sent.Items != 8 {
		t.Errorf("delivery = %+v sent %+v", got.Delivery, got.Sent)
	}
}

// A live send that took 3 attempts takes 3 attempts again with retries
// on; with retries off it fails.
func TestDeliveryCapturedRetries(t *testing.T) {
	in := withResult(inputs(), flow.Result{State: flow.StateOK, Attempts: 3, LatencyMs: 10})
	d := grpcDest("main", model.Traces)
	d.Retry = config.Retry{Enabled: on(), InitialInterval: ms(100), MaxInterval: ms(1000), MaxElapsedTime: ms(10000)}
	got := runOne(t, d, in).Delivery
	// 8 sends: 3 attempts each, 10 ms each, waits 100 + 200 ms.
	if got.Answers != "capture" || got.Attempts != 24 || got.Retried != 8 || got.Failed != 0 || got.MaxDelayMs < 330 {
		t.Errorf("retries on: %+v", got)
	}
	d.Retry.Enabled = new(bool)
	dest := runOne(t, d, in)
	if dest.Delivery.Failed != 8 || reasonItems(dest.Reasons, "send failed") != 8 {
		t.Errorf("retries off: %+v %+v", dest.Delivery, dest.Reasons)
	}
	// A short max_elapsed_time stops the retries.
	d.Retry = config.Retry{Enabled: on(), InitialInterval: ms(100), MaxInterval: ms(1000), MaxElapsedTime: ms(150)}
	if got := runOne(t, d, in).Delivery; got.Failed != 8 || got.Attempts != 16 {
		t.Errorf("max_elapsed_time: %+v", got)
	}
}

// A final error with a code that is not retryable fails at once.
func TestDeliveryNotRetryable(t *testing.T) {
	in := withResult(inputs(), flow.Result{State: flow.StateError, Attempts: 1, Code: "InvalidArgument"})
	d := grpcDest("main", model.Traces)
	d.Retry.Enabled = on()
	if got := runOne(t, d, in).Delivery; got.Failed != 8 || got.Attempts != 8 {
		t.Errorf("not retryable: %+v", got)
	}
	if !retryableCode("UNAVAILABLE") || !retryableCode("503") || retryableCode("resource_exhausted") {
		t.Error("retryableCode")
	}
}

// One worker that takes 1 s per send, a queue of 2: the requests that
// come while 2 wait are dropped.
func TestDeliveryQueueFull(t *testing.T) {
	in := withResult(inputs(), flow.Result{State: flow.StateOK, Attempts: 1, LatencyMs: 1000})
	d := grpcDest("main", model.Traces)
	d.Queue = config.Queue{Size: 2, Workers: 1}
	got := runOne(t, d, in)
	// 8 requests in 400 ms: the first goes out, 2 wait, 5 are dropped.
	if got.Delivery.QueueFull != 5 || got.Delivery.MaxQueue != 2 || got.Sent.Items != 3 ||
		reasonItems(got.Reasons, "queue full") != 5 {
		t.Errorf("queue: %+v sent %+v", got.Delivery, got.Sent)
	}
	d.Queue = config.Queue{Size: 100, Workers: 8}
	if got := runOne(t, d, in); got.Delivery.QueueFull != 0 || got.Delivery.MaxQueue != 0 {
		t.Errorf("enough workers: %+v", got.Delivery)
	}
}

// Fault injection gives the same answers each run; a timeout uses the
// destination's timeout.
func TestDeliveryFaults(t *testing.T) {
	d := grpcDest("main", model.Traces)
	d.Faults = &config.Faults{ErrorPercent: 100, ErrorCode: "unavailable", Latency: ms(5)}
	d.Retry = config.Retry{Enabled: on(), InitialInterval: ms(10), MaxInterval: ms(10), MaxElapsedTime: ms(35)}
	got := runOne(t, d, inputs()).Delivery
	if got.Answers != "faults" || got.Failed != 8 || got.Attempts != 8*3 {
		t.Errorf("faults: %+v", got)
	}
	d.Faults = &config.Faults{TimeoutPercent: 100}
	d.Timeout, d.Retry.Enabled = ms(50), new(bool)
	if got := runOne(t, d, inputs()).Delivery; got.Failed != 8 || got.MaxDelayMs < 50 {
		t.Errorf("timeouts: %+v", got)
	}
	d.Faults = &config.Faults{ErrorPercent: 50}
	a, b := runOne(t, d, inputs()).Delivery, runOne(t, d, inputs()).Delivery
	if a != b || a.Failed == 0 || a.Failed == 8 {
		t.Errorf("50%%: %+v %+v", a, b)
	}
}

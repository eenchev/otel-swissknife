package forwarder

import (
	"context"
	"slices"
	"testing"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
)

func TestGRPCFailureReadsRetryInfo(t *testing.T) {
	st, err := status.New(codes.ResourceExhausted, "throttled").
		WithDetails(&errdetails.RetryInfo{RetryDelay: durationpb.New(2 * time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	out := grpcFailure(st.Err())
	if !out.Retryable || out.RetryAfter != 2*time.Second {
		t.Errorf("outcome = retryable %v, retry after %v; want true, 2s", out.Retryable, out.RetryAfter)
	}
	if out := grpcFailure(status.Error(codes.Unavailable, "down")); out.RetryAfter != 0 {
		t.Errorf("no RetryInfo: retry after %v, want 0", out.RetryAfter)
	}
}

// The retryable gRPC codes of the OTLP spec.
func TestGRPCRetryableCodes(t *testing.T) {
	retry := []codes.Code{codes.Canceled, codes.DeadlineExceeded, codes.Aborted, codes.OutOfRange, codes.Unavailable, codes.DataLoss}
	for c := codes.OK; c <= codes.Unauthenticated; c++ {
		want := slices.Contains(retry, c)
		if got := grpcFailure(status.Error(c, "x")).Retryable; got != want {
			t.Errorf("%v: retryable %v, want %v", c, got, want)
		}
	}
	// RESOURCE_EXHAUSTED is retryable only with RetryInfo.
	st, _ := status.New(codes.ResourceExhausted, "big").WithDetails(&errdetails.RetryInfo{RetryDelay: durationpb.New(0)})
	if grpcFailure(st.Err()).Retryable {
		t.Error("RetryInfo of 0 s counts as a retry hint")
	}
}

// stopDest is a destination with retries on and the given sender.
func stopDest(s sender) *Destination {
	on := true
	d := &Destination{cfg: config.Destination{
		Name: "d", Timeout: config.Duration(time.Second), Queue: config.Queue{Size: 10, Workers: 1},
		Retry: config.Retry{
			Enabled: &on, InitialInterval: config.Duration(time.Hour), MaxInterval: config.Duration(time.Hour),
			MaxElapsedTime: config.Duration(24 * time.Hour),
		},
	}, sender: s, queue: make(chan *job, 10)}
	d.ctx, d.cancel = context.WithCancel(context.Background())
	return d
}

// A stop during the backoff of a retry ends the retry at once.
func TestStopDuringRetry(t *testing.T) {
	d := stopDest(&fakeSender{t: t, fails: 100})
	done := make(chan Outcome, 1)
	go func() { done <- d.sendWithRetry(tracesPayload(1)) }()
	time.Sleep(20 * time.Millisecond) // the first attempt fails, the backoff is 1 h
	d.cancel()
	select {
	case out := <-done:
		if out.State != flow.StateError || out.Attempts != 1 {
			t.Errorf("outcome: %+v", out)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the retry did not stop")
	}
	// After the stop, a failure is not retried.
	if out := d.sendWithRetry(tracesPayload(1)); out.Attempts != 1 {
		t.Errorf("retried after the stop: %+v", out)
	}
}

// A cancelled send gets the context error as a retryable gRPC Canceled,
// and a shutdown drops the queued jobs with an answer for each.
func TestShutdownAnswersQueuedJobs(t *testing.T) {
	gate := make(chan struct{})
	f := &fakeSender{t: t, entered: make(chan struct{}, 1), gate: gate}
	d := stopDest(f)
	d.wg.Add(1)
	go d.worker()
	replies := make([]chan Outcome, 3)
	for i := range replies {
		replies[i] = make(chan Outcome, 1)
		d.enqueue(&job{p: tracesPayload(1), reply: replies[i]})
	}
	<-f.entered // the worker sends the first job; the other two wait
	stopped := make(chan struct{})
	go func() { d.stop(); close(stopped) }()
	time.Sleep(20 * time.Millisecond)
	close(gate)
	<-stopped
	for i, r := range replies {
		select {
		case out := <-r:
			if i > 0 && out.State != flow.StateDropped {
				t.Errorf("job %d: %+v", i, out)
			}
		default:
			t.Errorf("job %d got no answer", i)
		}
	}
	if _, closed := f.state(); !closed {
		t.Error("the sender is open after stop")
	}
}

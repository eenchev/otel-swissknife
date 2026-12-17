package forwarder

import (
	"context"
	"net/http"
	"sync/atomic"
	"time"

	"google.golang.org/grpc/codes"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/numutil"
)

// faultSender wraps a destination's sender and injects the configured
// faults (config.Faults).
type faultSender struct {
	next sender
	f    config.Faults
	// roll returns a number in [0, 100); tests replace it.
	roll func() float64
	// The injected faults, by kind.
	errors, timeouts, partials atomic.Uint64
}

// FaultCounts are the faults that a destination injected, by kind.
type FaultCounts struct {
	Errors   uint64 `json:"errors"`
	Timeouts uint64 `json:"timeouts"`
	Partials uint64 `json:"partials"`
}

func (s *faultSender) counts() FaultCounts {
	return FaultCounts{Errors: s.errors.Load(), Timeouts: s.timeouts.Load(), Partials: s.partials.Load()}
}

var faultCodes = map[string]struct {
	grpc codes.Code
	http int
}{
	"unavailable":        {codes.Unavailable, http.StatusServiceUnavailable},
	"resource_exhausted": {codes.ResourceExhausted, http.StatusTooManyRequests},
	"internal":           {codes.Internal, http.StatusInternalServerError},
	"invalid_argument":   {codes.InvalidArgument, http.StatusBadRequest},
	"deadline_exceeded":  {codes.DeadlineExceeded, http.StatusGatewayTimeout},
	"unauthenticated":    {codes.Unauthenticated, http.StatusUnauthorized},
}

func (s *faultSender) chance(percent float64) bool {
	if percent <= 0 {
		return false
	}
	roll := s.roll
	if roll == nil {
		roll = func() float64 { return numutil.Float64() * 100 }
	}
	return roll() < percent
}

func (s *faultSender) send(ctx context.Context, p *Payload) Outcome {
	if wait := s.latency(); wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			s.timeouts.Add(1)
			return injected(faultCodes["deadline_exceeded"].grpc, 0, "timed out during injected latency")
		}
	}
	if s.chance(s.f.TimeoutPercent) {
		s.timeouts.Add(1)
		<-ctx.Done()
		return injected(codes.DeadlineExceeded, 0, "injected timeout")
	}
	if s.chance(s.f.ErrorPercent) {
		c := faultCodes[s.f.ErrorCode]
		s.errors.Add(1)
		return injected(c.grpc, c.http, "injected error: "+s.f.ErrorCode)
	}
	out := s.next.send(ctx, p)
	if out.State == flow.StateOK && s.chance(s.f.PartialPercent) {
		s.partials.Add(1)
		out.State = flow.StatePartial
		out.Rejected = min(max(s.f.PartialRejected, 1), int64(max(p.Items, 1)))
		out.ErrorMessage = "injected partial success"
		out.Error = out.ErrorMessage
	}
	return out
}

func (s *faultSender) latency() time.Duration {
	d := s.f.Latency.D()
	if j := s.f.Jitter.D(); j > 0 {
		d += time.Duration(numutil.IntN(int(j) + 1))
	}
	return d
}

// injected is the outcome of a fault: what a backend failing this way
// would answer, retryable as OTLP says.
func injected(c codes.Code, httpStatus int, msg string) Outcome {
	out := Outcome{
		Result:       flow.Result{State: flow.StateError, Error: msg, Code: c.String()},
		GRPCCode:     int(c),
		HTTPStatus:   httpStatus,
		ErrorMessage: msg,
	}
	switch c {
	case codes.Unavailable, codes.ResourceExhausted, codes.DeadlineExceeded:
		out.Retryable = true
	default:
	}
	return out
}

func (s *faultSender) close() error { return s.next.close() }

// Backends passes the load balancer's backends through.
func (s *faultSender) Backends() []string {
	if b, ok := s.next.(interface{ Backends() []string }); ok {
		return b.Backends()
	}
	return nil
}

package receiver

import (
	"net/http"
	"testing"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/eenchev/otel-swissknife/internal/forwarder"
)

func TestRetryAfterHeaderRoundsUp(t *testing.T) {
	for d, want := range map[time.Duration]string{
		500 * time.Millisecond: "1", time.Second: "1", 1500 * time.Millisecond: "2", 30 * time.Second: "30",
	} {
		if got := retryAfterHeader(d); got != want {
			t.Errorf("retryAfterHeader(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestGRPCErrorCarriesRetryInfo(t *testing.T) {
	err := grpcError(&forwarder.Outcome{HTTPStatus: 429, ErrorMessage: "slow down", RetryAfter: 3 * time.Second})
	st := status.Convert(err)
	if st.Code() != codes.ResourceExhausted || st.Message() != "slow down" {
		t.Fatalf("status = %v %q", st.Code(), st.Message())
	}
	var delay time.Duration
	for _, d := range st.Details() {
		if ri, ok := d.(*errdetails.RetryInfo); ok {
			delay = ri.GetRetryDelay().AsDuration()
		}
	}
	if delay != 3*time.Second {
		t.Errorf("RetryInfo delay = %v, want 3s", delay)
	}
	if len(status.Convert(grpcError(&forwarder.Outcome{GRPCCode: int(codes.Unavailable)})).Details()) != 0 {
		t.Error("no delay must give no RetryInfo")
	}
}

// Each code that a gRPC client can retry is a 503 for an HTTP client, which
// drops the data after a 500.
func TestHTTPErrorKeepsRetry(t *testing.T) {
	for _, c := range []codes.Code{codes.Unavailable, codes.Aborted, codes.Canceled, codes.OutOfRange, codes.DataLoss} {
		if got, _ := httpError(&forwarder.Outcome{GRPCCode: int(c)}); got != http.StatusServiceUnavailable {
			t.Errorf("%s: %d", c, got)
		}
	}
}

package forwarder

import (
	"testing"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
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

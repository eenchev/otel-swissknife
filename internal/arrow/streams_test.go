package arrow

import (
	"testing"
	"time"

	arrowpb "github.com/open-telemetry/otel-arrow/go/api/experimental/arrow/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestMaxStreams(t *testing.T) {
	Streams.SetMax(1)
	Streams.ResetRefused()
	refuseDelay = 50 * time.Millisecond
	t.Cleanup(func() { Streams.SetMax(0); refuseDelay = time.Second })
	rec := &recorder{}
	conn := start(t, rec.handle)

	first := rawStream(t, conn)
	// A batch makes sure that the first stream is open on the server.
	if err := first.Send(&arrowpb.BatchArrowRecords{BatchId: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Recv(); err != nil {
		t.Fatal(err)
	}
	begin := time.Now()
	second := rawStream(t, conn)
	_ = second.Send(&arrowpb.BatchArrowRecords{BatchId: 1})
	if _, err := second.Recv(); status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("second stream: %v", err)
	}
	if time.Since(begin) < refuseDelay {
		t.Error("the refusal did not wait")
	}
	if r := Streams.Report(); r.Open != 1 || r.Max != 1 || r.Refused != 1 {
		t.Errorf("report %+v", r)
	}

	// When the first stream ends, a new one opens.
	_ = first.CloseSend()
	if _, err := first.Recv(); err == nil {
		t.Fatal("first stream did not end")
	}
	deadline := time.Now().Add(30 * time.Second)
	for Streams.Report().Open != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	third := rawStream(t, conn)
	if err := third.Send(&arrowpb.BatchArrowRecords{BatchId: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := third.Recv(); err != nil {
		t.Errorf("third stream: %v", err)
	}
}

func TestNoStreamLimit(t *testing.T) {
	Streams.SetMax(-1)
	if Streams.Report().Max != 0 {
		t.Error("a negative limit is not 'no limit'")
	}
	for range 3 {
		if err := Streams.acquire(); err != nil {
			t.Fatal(err)
		}
	}
	for range 3 {
		Streams.release()
	}
}

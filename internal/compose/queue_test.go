package compose

import (
	"context"
	"testing"
	"testing/synctest"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/flow"
)

// With a destination that does not answer, Send waits after maxQueued
// requests: a load or a replay must not fill the memory.
func TestQueueWaitsForSlowDestination(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		answer := make(chan struct{})
		q := &Queue{
			closeFn: func() {}, lanes: make([]chan struct{}, 2), slots: make(chan struct{}, maxQueued),
			admit: func(context.Context, proto.Message, []byte) (*flow.Source, error) { return &flow.Source{}, nil },
			send: func(context.Context, *flow.Source, proto.Message, []byte, int) error {
				<-answer
				return nil
			},
		}
		const all = maxQueued + 50
		sent, done := 0, make(chan error, all)
		go func() {
			for range all {
				q.Send(t.Context(), nil, nil, 1, func(err error) { done <- err })
				sent++
			}
		}()
		synctest.Wait()
		if sent != maxQueued || len(done) != 0 {
			t.Errorf("%d requests in the queue, %d done; want %d and 0", sent, len(done), maxQueued)
		}
		close(answer)
		synctest.Wait()
		q.Close()
		if sent != all || len(done) != all {
			t.Errorf("%d sent, %d done; want %d", sent, len(done), all)
		}
	})
}

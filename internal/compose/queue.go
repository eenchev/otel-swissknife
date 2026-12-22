package compose

import (
	"context"
	"sync"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/flow"
)

// maxQueued is the most requests of one queue that wait for their commit in
// the archive, for their lane or for their answer. Without it, a slow
// destination would fill the memory with requests.
const maxQueued = 256

// Queue sends the requests of a load or a replay. On an ingestor, a
// request for the proxy pipeline first goes to the archive, which takes the
// time of a commit. The queue lets many requests wait for their commits at
// the same time, and then sends them on in at most `lanes` lanes: with one
// lane, one after the other in their order.
type Queue struct {
	send func(ctx context.Context, src *flow.Source, msg proto.Message, raw []byte, items int) error
	// admit writes a request to the archive; nil: Send calls send itself.
	admit   func(ctx context.Context, msg proto.Message, raw []byte) (*flow.Source, error)
	closeFn func()

	mu    sync.Mutex
	lanes []chan struct{} // closed when the last request of the lane is sent
	next  int
	slots chan struct{}
	wg    sync.WaitGroup
}

// SyncQueue calls send for each request.
func SyncQueue(send SendFunc) *Queue {
	return &Queue{send: func(ctx context.Context, _ *flow.Source, msg proto.Message, raw []byte, items int) error {
		return send(ctx, msg, raw, items)
	}, closeFn: func() {}}
}

// Send sends a request and calls done with its result. It can return before
// that; it waits when too many requests are in the queue. A request that
// went to the archive is always sent, also when ctx ends.
func (q *Queue) Send(ctx context.Context, msg proto.Message, raw []byte, items int, done func(error)) {
	if q.admit == nil {
		done(q.send(ctx, nil, msg, raw, items))
		return
	}
	select {
	case q.slots <- struct{}{}:
	case <-ctx.Done():
		done(ctx.Err())
		return
	}
	q.mu.Lock()
	lane := q.next % len(q.lanes)
	before, after := q.lanes[lane], make(chan struct{})
	q.lanes[lane] = after
	q.next++
	q.mu.Unlock()
	q.wg.Go(func() {
		defer func() { <-q.slots }()
		src, err := q.admit(context.WithoutCancel(ctx), msg, raw)
		if before != nil {
			<-before
		}
		if err == nil {
			err = q.send(ctx, src, msg, raw, items)
		}
		close(after)
		done(err)
	})
}

// Wait waits for the results of all requests.
func (q *Queue) Wait() { q.wg.Wait() }

// Close waits and closes the connection.
func (q *Queue) Close() {
	q.Wait()
	q.closeFn()
}

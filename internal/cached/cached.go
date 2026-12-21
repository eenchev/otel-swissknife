// Package cached keeps a value that is slow to read, such as a view of the
// shared storage, for many callers at the same time.
package cached

import (
	"context"
	"sync"
	"time"
)

const (
	// loadTimeout limits one read. A read has its own time limit: a caller
	// that goes away does not stop it for the others.
	loadTimeout = 30 * time.Second
	// patience is how long a caller waits for a new value when there is an
	// old one.
	patience = 2 * time.Second
)

// Value is a value that is read again when it is older than TTL. At most
// one read runs at a time, and a failed read is tried again only after TTL:
// slow or failing storage does not make the callers queue.
type Value[T any] struct {
	TTL time.Duration

	mu   sync.Mutex
	val  T
	ok   bool // val is from a good read
	err  error
	read time.Time     // the start of the last complete read
	busy chan struct{} // closes when the running read ends; nil: none
}

// Get returns the value. When it is older than TTL, one caller reads it
// with load and waits for a short time; the other callers get the old
// value. Without an old value, all wait for the read, or until ctx ends.
// ok tells whether there is a value from a good read; err is the error of
// the last read, also when an old value stays.
func (c *Value[T]) Get(
	ctx context.Context, now time.Time, load func(context.Context) (T, error),
) (val T, ok bool, err error) {
	c.mu.Lock()
	if !c.read.IsZero() && now.Sub(c.read) < c.TTL {
		defer c.mu.Unlock()
		return c.val, c.ok, c.err
	}
	if c.busy != nil && c.ok {
		defer c.mu.Unlock()
		return c.val, c.ok, c.err
	}
	if c.busy == nil {
		c.busy = make(chan struct{})
		go c.load(context.WithoutCancel(ctx), now, c.busy, load)
	}
	busy, old := c.busy, c.ok
	c.mu.Unlock()

	var late <-chan time.Time // never without an old value
	if old {
		t := time.NewTimer(patience)
		defer t.Stop()
		late = t.C
	}
	select {
	case <-busy:
	case <-late:
	case <-ctx.Done():
		if !old {
			return val, false, ctx.Err()
		}
	}
	c.mu.Lock()
	val, ok, err = c.val, c.ok, c.err
	c.mu.Unlock()
	if !ok && err == nil { // Forget let the first read go: read again
		return c.Get(ctx, now, load)
	}
	return val, ok, err
}

// load reads the value. The result of a read that Forget let go is
// dropped.
func (c *Value[T]) load(ctx context.Context, now time.Time, busy chan struct{}, load func(context.Context) (T, error)) {
	defer close(busy)
	ctx, cancel := context.WithTimeout(ctx, loadTimeout)
	defer cancel()
	v, err := load(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.busy != busy {
		return
	}
	c.busy, c.read, c.err = nil, now, err
	if err == nil {
		c.val, c.ok = v, true
	}
}

// Forget makes the next Get read again, for example after a write. A read
// that runs now can have the state before the write: it does not count.
func (c *Value[T]) Forget() {
	c.mu.Lock()
	c.read, c.busy = time.Time{}, nil
	c.mu.Unlock()
}

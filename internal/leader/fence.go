package leader

import (
	"context"

	"github.com/eenchev/otel-swissknife/internal/objstore"
)

// Fence returns st for the work of the leader: its writes work only while e
// leads, and a write that is not done when the lease can end is cancelled.
// Thus a leader that was paused or cut off cannot write in the term of the
// next one. Reads always work.
func (e *Elector) Fence(st objstore.Store) objstore.Store { return fenced{Store: st, e: e} }

type fenced struct {
	objstore.Store
	e *Elector
}

// term is ctx with the end of the lease as its deadline.
func (f fenced) term(ctx context.Context) (context.Context, context.CancelFunc, error) {
	f.e.mu.Lock()
	defer f.e.mu.Unlock()
	if !f.e.leading() {
		return nil, nil, ErrLost
	}
	ctx, cancel := context.WithTimeoutCause(ctx, f.e.left(), ErrLost)
	return ctx, cancel, nil
}

func (f fenced) Put(ctx context.Context, key string, data []byte) (objstore.Object, error) {
	ctx, cancel, err := f.term(ctx)
	if err != nil {
		return objstore.Object{}, err
	}
	defer cancel()
	return f.Store.Put(ctx, key, data)
}

func (f fenced) Create(ctx context.Context, key string, data []byte) (objstore.Object, error) {
	ctx, cancel, err := f.term(ctx)
	if err != nil {
		return objstore.Object{}, err
	}
	defer cancel()
	return f.Store.Create(ctx, key, data)
}

func (f fenced) Replace(ctx context.Context, key string, data []byte, etag string) (objstore.Object, error) {
	ctx, cancel, err := f.term(ctx)
	if err != nil {
		return objstore.Object{}, err
	}
	defer cancel()
	return f.Store.Replace(ctx, key, data, etag)
}

func (f fenced) Delete(ctx context.Context, key string) error {
	ctx, cancel, err := f.term(ctx)
	if err != nil {
		return err
	}
	defer cancel()
	return f.Store.Delete(ctx, key)
}

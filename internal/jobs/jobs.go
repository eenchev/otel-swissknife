// Package jobs keeps the background runs of the load generator and of
// replay: a numbered list of runs with their status, a stop for each run
// and a wait for all of them at shutdown.
package jobs

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"time"
)

// keep is how many runs the list keeps; the oldest ended run goes first.
const keep = 20

// Run is one run and its status S.
type Run[S any] struct {
	ID     string
	mu     sync.Mutex
	st     S
	cancel context.CancelFunc
	ended  chan struct{} // closed when the run ended
}

// NewRun makes a run that is not in a list; cancel may be nil.
func NewRun[S any](id string, st S, cancel context.CancelFunc) *Run[S] {
	if cancel == nil {
		cancel = func() {}
	}
	return &Run[S]{ID: id, st: st, cancel: cancel, ended: make(chan struct{})}
}

func (r *Run[S]) done() bool {
	select {
	case <-r.ended:
		return true
	default:
		return false
	}
}

// Status returns a copy of the status.
func (r *Run[S]) Status() S {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.st
}

// Update changes the status under the lock.
func (r *Run[S]) Update(fn func(*S)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fn(&r.st)
}

// List is the runs of one kind.
type List[S any] struct {
	mu   sync.Mutex
	runs []*Run[S]
	next int
	wg   sync.WaitGroup
}

// Running counts the runs that did not end.
func (l *List[S]) Running() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, r := range l.runs {
		if !r.done() {
			n++
		}
	}
	return n
}

// Start adds a run with the status that first makes from its id, and runs
// body in a goroutine. The run ends when body returns. cancel stops it.
func (l *List[S]) Start(cancel context.CancelFunc, first func(id string) S, body func(*Run[S])) *Run[S] {
	l.mu.Lock()
	l.next++
	id := strconv.Itoa(l.next)
	r := NewRun(id, first(id), cancel)
	l.runs = append(l.runs, r)
	if len(l.runs) > keep {
		if i := slices.IndexFunc(l.runs, func(r *Run[S]) bool { return r.done() }); i >= 0 {
			l.runs = slices.Delete(l.runs, i, i+1)
		}
	}
	l.mu.Unlock()
	l.wg.Go(func() {
		defer close(r.ended)
		defer cancel()
		body(r)
	})
	return r
}

// Statuses returns the statuses, newest first.
func (l *List[S]) Statuses() []S {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]S, 0, len(l.runs))
	for i := len(l.runs) - 1; i >= 0; i-- {
		out = append(out, l.runs[i].Status())
	}
	return out
}

func (l *List[S]) find(id string) *Run[S] {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, r := range l.runs {
		if r.ID == id {
			return r
		}
	}
	return nil
}

// Get returns the status of one run; false for an unknown id.
func (l *List[S]) Get(id string) (S, bool) {
	if r := l.find(id); r != nil {
		return r.Status(), true
	}
	var zero S
	return zero, false
}

// Update changes the status of one run.
func (l *List[S]) Update(id string, fn func(*S)) {
	if r := l.find(id); r != nil {
		r.Update(fn)
	}
}

// stopWait is how long Stop waits for the end of the run: the requests in
// flight can take longer.
const stopWait = time.Second

// Stop cancels one run and waits a short time for its end, so that its next
// status tells it; false for an unknown id.
func (l *List[S]) Stop(id string) bool {
	r := l.find(id)
	if r == nil {
		return false
	}
	r.cancel()
	select {
	case <-r.ended:
	case <-time.After(stopWait):
	}
	return true
}

// Close cancels every run and waits until all of them end.
func (l *List[S]) Close() {
	l.mu.Lock()
	for _, r := range l.runs {
		r.cancel()
	}
	l.mu.Unlock()
	l.wg.Wait()
}

// SleepUntil waits until t; false when ctx ends first.
func SleepUntil(ctx context.Context, t time.Time) bool {
	d := time.Until(t)
	if d <= 0 {
		return ctx.Err() == nil
	}
	tm := time.NewTimer(d)
	defer tm.Stop()
	select {
	case <-tm.C:
		return true
	case <-ctx.Done():
		return false
	}
}

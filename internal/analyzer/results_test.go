package analyzer

import (
	"context"
	"errors"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
)

// fakeResults keeps the committed marks of each partition in memory, as
// the shared storage would.
type fakeResults struct {
	mu         sync.Mutex
	marks      map[int]map[archive.Stream]uint64
	claims     int
	commits    int
	dropped    []int
	failClaim  bool
	failCommit bool
}

func newResults() *fakeResults { return &fakeResults{marks: map[int]map[archive.Stream]uint64{}} }

func (r *fakeResults) Claim(_ context.Context, l *archive.Lease) (map[archive.Stream]uint64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failClaim {
		return nil, errors.New("storage down")
	}
	r.claims++
	return maps.Clone(r.marks[l.Partition]), nil
}

func (r *fakeResults) Commit(_ context.Context, l *archive.Lease, pos map[archive.Stream]uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failCommit {
		return errors.New("storage down")
	}
	r.commits++
	r.marks[l.Partition] = maps.Clone(pos)
	return nil
}

func (r *fakeResults) Drop(p int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dropped = append(r.dropped, p)
}

func (r *fakeResults) set(fn func(r *fakeResults)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fn(r)
}

func steps(t *testing.T, a *Analyzer, n int) {
	t.Helper()
	for range n {
		a.Step(t.Context(), time.Now())
	}
}

// The findings commit before the checkpoints: a failed commit moves no
// checkpoint, and the next commit moves them.
func TestCommitBeforeCheckpoint(t *testing.T) {
	f := newFixture(t, 2)
	f.write(t, 20)
	r := newResults()
	r.failCommit = true
	h := &handler{}
	a := New(f.ar, anaX, h, Config{CommitEvery: time.Nanosecond, Batch: 100, Results: r})
	steps(t, a, 2)
	if got := f.checkpointed(t); got != 0 || a.Stats.Errors.Load() == 0 {
		t.Fatalf("checkpoint at %d events after a failed findings commit", got)
	}
	r.set(func(r *fakeResults) { r.failCommit = false })
	steps(t, a, 1)
	if got := f.checkpointed(t); got != 20 || a.Stats.Commits.Load() != 2 {
		t.Errorf("checkpoint %d, commits %d", got, a.Stats.Commits.Load())
	}
	if h.detected != 20 {
		t.Errorf("detected %d, want 20", h.detected)
	}
}

// A crash after the findings commit and before the checkpoint moves: the
// next holder processes the segments again for the captures, but the
// detectors skip them.
func TestReplayAfterCommit(t *testing.T) {
	f := newFixture(t, 1)
	f.write(t, 10)
	r := newResults()
	h := &handler{}
	a := New(f.ar, anaX, h, Config{CommitEvery: time.Nanosecond, Batch: 100, Results: r})
	f.st.SetFail(func(op, key string) error {
		if (op == "replace" || op == "create") && strings.Contains(key, "/cp/") {
			return errors.New("crash")
		}
		return nil
	})
	steps(t, a, 1)
	f.st.SetFail(nil)
	if f.checkpointed(t) != 0 || r.commits != 1 {
		t.Fatalf("checkpoint %d, commits %d", f.checkpointed(t), r.commits)
	}
	// a crashes; b takes the partition after the lease expires.
	h2 := &handler{}
	b := New(f.ar, anaY, h2, Config{CommitEvery: time.Nanosecond, Batch: 100, Results: r, LeaseTTL: time.Second})
	b.Step(t.Context(), time.Now().Add(time.Minute))
	b.Step(t.Context(), time.Now().Add(time.Minute))
	if h2.count() != 10 || h2.detected != 0 || b.Stats.Replayed.Load() == 0 {
		t.Errorf("handled %d, detected %d, replayed %d: want 10, 0, >0",
			h2.count(), h2.detected, b.Stats.Replayed.Load())
	}
	if got := f.checkpointed(t); got != 10 {
		t.Errorf("checkpoint %d, want 10", got)
	}
	// New events after the replay get the detectors again.
	f.write(t, 5)
	b.Step(t.Context(), time.Now().Add(time.Minute))
	if h2.detected != 5 {
		t.Errorf("detected %d new events, want 5", h2.detected)
	}
}

// A failed claim leaves the partition alone until a claim works.
func TestClaimFirst(t *testing.T) {
	f := newFixture(t, 1)
	f.write(t, 5)
	r := newResults()
	r.failClaim = true
	h := &handler{}
	a := New(f.ar, anaX, h, Config{CommitEvery: time.Nanosecond, Results: r})
	steps(t, a, 2)
	if h.count() != 0 || a.Stats.Errors.Load() == 0 {
		t.Fatalf("handled %d events of an unclaimed partition", h.count())
	}
	r.set(func(r *fakeResults) { r.failClaim = false })
	steps(t, a, 2)
	if h.count() != 5 || r.claims != 1 || a.Stats.Claims.Load() != 1 {
		t.Errorf("handled %d, claims %d", h.count(), r.claims)
	}
	a.release(t.Context())
	if len(r.dropped) != 1 {
		t.Errorf("dropped %v after the release", r.dropped)
	}
}

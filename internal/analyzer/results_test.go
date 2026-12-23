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
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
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
	changed    []int
	shareErr   error
}

func newResults() *fakeResults { return &fakeResults{marks: map[int]map[archive.Stream]uint64{}} }

func (r *fakeResults) Claim(_ context.Context, l *archive.Lease) (marks map[archive.Stream]uint64, lost bool, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failClaim {
		return nil, false, errors.New("storage down")
	}
	r.claims++
	return maps.Clone(r.marks[l.Partition]), false, nil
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

func (r *fakeResults) Share(context.Context, bool) ([]int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	changed := r.changed
	r.changed = nil
	return changed, r.shareErr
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

// An analyzer loses its lease and takes it again before the commit: the
// new detector set starts from the committed findings, thus it needs the
// events after them again. The captures have them already.
func TestLostLeaseTakenAgain(t *testing.T) {
	f := newFixture(t, 1)
	r := newResults()
	h := &handler{}
	a := New(f.ar, anaX, h, Config{CommitEvery: time.Hour, LeaseTTL: time.Second, Batch: 100, Results: r})
	f.write(t, 10)
	now := time.Now()
	a.Step(t.Context(), now)
	if h.detected != 10 || h.captured != 10 {
		t.Fatalf("detected %d, captured %d", h.detected, h.captured)
	}
	a.Step(t.Context(), now.Add(time.Minute)) // the lease expired
	a.Step(t.Context(), now.Add(time.Minute))
	if a.Stats.LeasesLost.Load() != 1 || r.claims != 2 {
		t.Fatalf("leases lost %d, claims %d", a.Stats.LeasesLost.Load(), r.claims)
	}
	if h.detected != 20 || h.captured != 10 {
		t.Errorf("after the second claim: detected %d, want 20; captured %d, want 10", h.detected, h.captured)
	}
}

// A segment that cannot be read stops only its own stream.
func TestBadSegmentStopsOnlyItsStream(t *testing.T) {
	f := newFixture(t, 1)
	f.write(t, 5) // boot-1, the first stream
	f.write(t, 5) // boot-2
	f.st.SetFail(func(op, key string) error {
		if op == "get" && strings.Contains(key, "/seg/") && strings.Contains(key, "boot-1") {
			return errors.New("bad segment")
		}
		return nil
	})
	h := &handler{}
	a := New(f.ar, anaX, h, Config{CommitEvery: time.Nanosecond, Batch: 100})
	steps(t, a, 1)
	if h.count() != 5 || a.Stats.Errors.Load() != 1 || f.checkpointed(t) != 5 {
		t.Errorf("handled %d, errors %d, checkpoint %d", h.count(), a.Stats.Errors.Load(), f.checkpointed(t))
	}
	f.st.SetFail(nil)
	steps(t, a, 1)
	if h.count() != 10 {
		t.Errorf("handled %d after the segment is back, want 10", h.count())
	}
}

// A storage error on a payload leaves the whole step for a retry: no
// event of the segments is handled two times. A payload with other data
// is a bad event, not an endless retry.
func TestPayloadErrors(t *testing.T) {
	f := newFixture(t, 1)
	w, err := f.ar.NewWriter(archive.Instance{ID: "ing-p", Boot: "b"},
		archive.WriterConfig{MaxSegmentEvents: 3, MaxSegmentAge: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i, ref := range []*ingest.Ref{nil, {Key: "p1", Size: 4, SHA256: "other"}, nil} {
		wg.Go(func() {
			ev := &ingest.Event{
				Signal: model.Traces, Protocol: ingest.ProtocolOTLP, Received: time.Now(), Items: 1,
				Canonical: []byte{byte(i)}, CanonicalRef: ref,
			}
			if ref != nil {
				ev.Canonical = nil
			}
			if err := w.Append(t.Context(), ev); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	w.Close(t.Context())
	if _, err := f.st.Create(t.Context(), "ingress/v1/default/payloads/ing-p.b/p1", []byte("data")); err != nil {
		t.Fatal(err)
	}
	h := &handler{}
	a := New(f.ar, anaX, h, Config{CommitEvery: time.Nanosecond, Batch: 100})
	f.st.SetFail(func(op, key string) error {
		if op == "get" && strings.Contains(key, "/payloads/") {
			return errors.New("timeout")
		}
		return nil
	})
	steps(t, a, 2)
	if h.count() != 0 || a.Stats.Failed.Load() != 0 {
		t.Fatalf("handled %d, failed %d during the storage error", h.count(), a.Stats.Failed.Load())
	}
	f.st.SetFail(nil)
	steps(t, a, 2)
	if h.count() != 2 || a.Stats.Failed.Load() != 1 || a.Stats.Duplicates.Load() != 0 {
		t.Errorf("handled %d, failed %d, duplicates %d: want 2, 1, 0",
			h.count(), a.Stats.Failed.Load(), a.Stats.Duplicates.Load())
	}
}

// Findings that change without a new event get a commit too, until one
// works. A failed exchange stops nothing.
func TestCommitOfSharedFindings(t *testing.T) {
	f := newFixture(t, 2)
	f.write(t, 20)
	r := newResults()
	a := New(f.ar, anaX, &handler{}, Config{CommitEvery: time.Nanosecond, Batch: 100, Results: r})
	steps(t, a, 3)
	commits := func() (n int) {
		r.set(func(r *fakeResults) { n = r.commits })
		return n
	}
	before := commits()
	steps(t, a, 2)
	if commits() != before {
		t.Fatal("a commit without a change")
	}
	marks := maps.Clone(r.marks[1])
	r.set(func(r *fakeResults) {
		r.changed, r.shareErr, r.failCommit = []int{1, 77}, errors.New("storage down"), true
	})
	steps(t, a, 2)
	r.set(func(r *fakeResults) { r.shareErr, r.failCommit = nil, false })
	steps(t, a, 3)
	if n := commits(); n != before+1 {
		t.Errorf("%d commits after a change, want 1", n-before)
	}
	if !maps.Equal(marks, r.marks[1]) {
		t.Errorf("the marks moved from %v to %v", marks, r.marks[1])
	}
}

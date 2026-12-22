package analyzer

import (
	"context"
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/objstore"
)

// failing makes op on the keys with part fail.
func failing(ops, part string) func(op, key string) error {
	return func(op, key string) error {
		if strings.Contains(ops, op) && strings.Contains(key, part) {
			return errors.New("storage down")
		}
		return nil
	}
}

// The findings are ahead of the checkpoints (a crash between the commit
// and the checkpoint moves), and the replay takes more than one step and
// one commit: the marks do not move back, and no event is counted twice.
func TestLongReplayCountsOnce(t *testing.T) {
	f := newFixture(t, 1)
	f.write(t, 40) // at least 8 segments
	r := newResults()
	f.st.SetFail(failing("create replace", "/cp/"))
	a := New(f.ar, anaX, &handler{}, Config{CommitEvery: time.Nanosecond, Batch: 100, Results: r})
	steps(t, a, 1)
	f.st.SetFail(nil)
	marks := maps.Clone(r.marks[0])
	if f.checkpointed(t) != 0 || r.commits != 1 {
		t.Fatalf("checkpoint %d, commits %d", f.checkpointed(t), r.commits)
	}

	h := &handler{}
	b := New(f.ar, anaY, h, Config{CommitEvery: time.Nanosecond, Batch: 1, Results: r})
	later := time.Now().Add(time.Minute)
	for range 3 {
		b.Step(t.Context(), later)
	}
	if !maps.Equal(r.marks[0], marks) {
		t.Errorf("marks during the replay %v, want %v", r.marks[0], marks)
	}
	// b crashes during the replay; c goes on.
	h2 := &handler{}
	c := New(f.ar, anaX, h2, Config{CommitEvery: time.Nanosecond, Batch: 1, Results: r})
	for range 40 {
		c.Step(t.Context(), later.Add(time.Minute))
	}
	if h.detected != 0 || h2.detected != 0 || f.checkpointed(t) != 40 {
		t.Errorf("the detectors got %d and %d events again; checkpoint %d", h.detected, h2.detected, f.checkpointed(t))
	}
}

// After a restart, one stream cannot be read while another one commits:
// the mark of the first one stays.
func TestUnreadStreamKeepsItsMark(t *testing.T) {
	f := newFixture(t, 1)
	f.write(t, 10) // boot-1
	r := newResults()
	f.st.SetFail(failing("create replace", "/cp/"))
	steps(t, New(f.ar, anaX, &handler{}, Config{CommitEvery: time.Nanosecond, Batch: 100, Results: r}), 1)
	f.write(t, 5) // boot-2
	f.st.SetFail(failing("get", "boot-1/"))
	// The segments of boot-1 cannot be read, its checkpoint can.
	h := &handler{}
	b := New(f.ar, anaY, h, Config{CommitEvery: time.Nanosecond, Batch: 100, Results: r})
	later := time.Now().Add(time.Minute)
	b.Step(t.Context(), later)
	f.st.SetFail(nil)
	b.Step(t.Context(), later)
	b.Step(t.Context(), later)
	if h.detected != 5 || h.count() != 15 {
		t.Errorf("detected %d events, want only the 5 new ones; handled %d", h.detected, h.count())
	}
}

// slowStore blocks the reads of the segments until their time ends, as a
// slow bucket does, and refuses each call after the end of its time.
type slowStore struct {
	objstore.Store
	slow string // the segments with this in their key are slow
}

func (s *slowStore) Get(ctx context.Context, key string, n int64) ([]byte, objstore.Object, error) {
	if s.slow != "" && strings.Contains(key, "/seg/") && strings.Contains(key, s.slow) {
		<-ctx.Done()
	}
	if ctx.Err() != nil {
		return nil, objstore.Object{}, ctx.Err()
	}
	return s.Store.Get(ctx, key, n)
}

func (s *slowStore) Create(ctx context.Context, key string, b []byte) (objstore.Object, error) {
	if ctx.Err() != nil {
		return objstore.Object{}, ctx.Err()
	}
	return s.Store.Create(ctx, key, b)
}

func (s *slowStore) Replace(ctx context.Context, key string, b []byte, etag string) (objstore.Object, error) {
	if ctx.Err() != nil {
		return objstore.Object{}, ctx.Err()
	}
	return s.Store.Replace(ctx, key, b, etag)
}

// The reads use all the time of the step: the commit still runs, else the
// checkpoints would never move under overload. The lease stays.
func TestCommitAfterSlowReads(t *testing.T) {
	f := newFixture(t, 1)
	f.write(t, 5) // boot-1: fast
	f.write(t, 5) // boot-2: slow
	f.st.Store = &slowStore{Store: f.st.Store, slow: "boot-2"}
	r := newResults()
	a := New(f.ar, anaX, &handler{}, Config{
		CommitEvery: time.Nanosecond, Batch: 100, LeaseTTL: 3 * time.Second, StepTimeout: 300 * time.Millisecond, Results: r,
	})
	steps(t, a, 2)
	if f.checkpointed(t) != 5 || r.commits == 0 || a.Stats.LeasesLost.Load() != 0 {
		t.Errorf("checkpoint %d, commits %d, leases lost %d", f.checkpointed(t), r.commits, a.Stats.LeasesLost.Load())
	}
}

// The commit record of the findings is gone, the checkpoint is not: the
// findings miss the processed events, and a counter tells it.
func TestCheckpointAfterMarkIsALoss(t *testing.T) {
	f := newFixture(t, 1)
	f.write(t, 5)
	steps(t, New(f.ar, anaX, &handler{}, Config{CommitEvery: time.Nanosecond, Batch: 100, Results: newResults()}), 1)
	f.write(t, 5)
	b := New(f.ar, anaY, &handler{}, Config{CommitEvery: time.Nanosecond, Batch: 100, Results: newResults()})
	for range 3 {
		b.Step(t.Context(), time.Now().Add(time.Minute))
	}
	if b.Stats.Lost.Load() != 1 {
		t.Errorf("%d losses, want 1: the first stream", b.Stats.Lost.Load())
	}
}

// The storage did a lease renewal and a checkpoint move, but the answers
// were lost: the analyzer keeps its lease and its findings, and counts the
// events of the checkpoint one time.
func TestLostAnswersKeepTheLease(t *testing.T) {
	for _, lost := range []error{context.DeadlineExceeded, objstore.ErrConflict} {
		t.Run(lost.Error(), func(t *testing.T) {
			f := newFixture(t, 1)
			f.write(t, 5)
			r := newResults()
			a := New(f.ar, anaX, &handler{}, Config{
				CommitEvery: time.Nanosecond, Batch: 100, LeaseTTL: 30 * time.Second, Results: r,
			})
			now := time.Now()
			a.Step(t.Context(), now)
			f.write(t, 5)
			f.st.SetLose(func(string, string) error { return lost })
			a.Step(t.Context(), now.Add(11*time.Second)) // renews
			f.st.SetLose(nil)
			a.Step(t.Context(), now.Add(22*time.Second))
			a.Step(t.Context(), now.Add(23*time.Second))
			if a.Stats.LeasesLost.Load() != 0 || r.claims != 1 || f.checkpointed(t) != 10 {
				t.Errorf("leases lost %d, claims %d, checkpoint %d", a.Stats.LeasesLost.Load(), r.claims, f.checkpointed(t))
			}
			a.release(t.Context())
			if _, err := f.ar.Acquire(t.Context(), 0, anaY, time.Second, now.Add(24*time.Second)); err != nil {
				t.Errorf("the lease is not free after the release: %v", err)
			}
		})
	}
}

// A real holder change is still a lost lease.
func TestReplacedLeaseIsLost(t *testing.T) {
	f := newFixture(t, 1)
	now := time.Now()
	l, err := f.ar.Acquire(t.Context(), 0, anaX, time.Second, now)
	if err != nil {
		t.Fatal(err)
	}
	other, err := f.ar.Acquire(t.Context(), 0, anaY, time.Minute, now.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	// The clock of the old holder is late: it thinks that its lease is valid.
	if err := f.ar.Renew(t.Context(), l, time.Minute, now); !errors.Is(err, archive.ErrLeaseLost) {
		t.Errorf("renew of the old holder: %v", err)
	}
	if err := f.ar.Release(t.Context(), l, now); err != nil {
		t.Error(err)
	}
	if err := f.ar.Renew(t.Context(), other, time.Minute, now.Add(3*time.Second)); err != nil {
		t.Errorf("the release of the old holder took the lease of the new one: %v", err)
	}
}

package leader

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
)

// timing are the default times of leader_election.
var timing = Timing{Interval: 2 * time.Second, Timeout: time.Second, Threshold: 3}

const (
	ttl   = 9 * time.Second
	every = 2 * time.Second
)

func newStore(t *testing.T) objstore.Store {
	t.Helper()
	st, err := objstore.NewFile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func candidate(t *testing.T, st objstore.Store, id string) *Elector {
	t.Helper()
	e, err := New(st, "default", "main", id, "boot-"+id, timing)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// acquire waits for e to lead, at most limit, and returns the time that it
// took.
func acquire(t *testing.T, e *Elector, limit time.Duration) time.Duration {
	t.Helper()
	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), limit)
	defer cancel()
	if err := e.Acquire(ctx); err != nil {
		t.Fatalf("%s does not lead after %s: %v", e.instance, limit, err)
	}
	return time.Since(start)
}

// hold renews the lease of e in the background; the result of Hold comes on
// the channel.
func hold(ctx context.Context, e *Elector) <-chan error {
	out := make(chan error, 1)
	go func() { out <- e.Hold(ctx) }()
	return out
}

func TestOneLeader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := newStore(t)
		a, b := candidate(t, st, "a"), candidate(t, st, "b")
		if d := acquire(t, a, time.Second); d != 0 {
			t.Errorf("the first candidate waited %s", d)
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := hold(ctx, a)
		wait, stop := context.WithTimeout(t.Context(), time.Hour)
		defer stop()
		if err := b.Acquire(wait); err == nil {
			t.Fatal("two leaders")
		}
		if !a.Leading() || b.Leading() {
			t.Fatal("a does not lead alone")
		}
		if s := b.Stats(); s.Epoch != 1 || s.Leading || s.Age > every || s.Changes != 0 {
			t.Errorf("standby: %+v", s)
		}
		// A normal stop hands over at the next look of the standby.
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if err := a.Release(t.Context()); err != nil {
			t.Fatal(err)
		}
		if d := acquire(t, b, ttl); d > every {
			t.Errorf("the handover took %s", d)
		}
		if s := b.Stats(); s.Epoch != 2 || !s.Leading || s.Changes != 1 || a.Leading() {
			t.Errorf("new leader: %+v", s)
		}
	})
}

// A leader that dies does not release the lease: the standby waits for the
// TTL, and the dead leader stopped to lead before that.
func TestDeadLeader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := newStore(t)
		a, b := candidate(t, st, "a"), candidate(t, st, "b")
		acquire(t, a, time.Second)
		if d := acquire(t, b, time.Minute); d < ttl || d > ttl+every {
			t.Errorf("the takeover took %s", d)
		}
		if a.Leading() {
			t.Error("the dead leader leads")
		}
		// The old leader comes back: it must not renew.
		if err := <-hold(t.Context(), a); !errors.Is(err, ErrLost) {
			t.Errorf("hold: %v", err)
		}
		if !b.Leading() {
			t.Error("b lost the lease")
		}
	})
}

// A container that starts again in the same pod does not wait for the lease
// of the process before it. Another pod waits.
func TestRestartInPod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := newStore(t)
		a, again, other := candidate(t, st, "a"), candidate(t, st, "again"), candidate(t, st, "other")
		a.Pod, again.Pod, other.Pod = "pod-1", "pod-1", "pod-2"
		acquire(t, a, time.Second)
		if ok, err := other.try(t.Context()); ok || err != nil {
			t.Fatalf("another pod: %v %v", ok, err)
		}
		if d := acquire(t, again, time.Minute); d != 0 || again.Stats().Epoch != 2 {
			t.Errorf("the same pod waited %s: %+v", d, again.Stats())
		}
		// Processes without a pod never match.
		if ok, err := candidate(t, st, "c").try(t.Context()); ok || err != nil {
			t.Errorf("no pod: %v %v", ok, err)
		}
	})
}

// The leader that cannot reach the storage stops before a standby can take
// the lease, also when only its own way to the storage is broken.
func TestLeaderLosesStorage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := newStore(t)
		broken := &objstoretest.Faulty{Store: st}
		a, b := candidate(t, broken, "a"), candidate(t, st, "b")
		acquire(t, a, time.Second)
		done := hold(t.Context(), a)
		time.Sleep(ttl) // some good renewals
		start := time.Now()
		broken.SetFail(func(string, string) error { return objstoretest.ErrInjected })
		took := make(chan time.Duration, 1)
		go func() { took <- acquire(t, b, time.Minute) }()
		if err := <-done; !errors.Is(err, ErrLost) {
			t.Errorf("hold: %v", err)
		}
		lost := time.Since(start)
		<-took
		if led := time.Since(start); lost > ttl/5*4 || led <= lost {
			t.Errorf("a stopped after %s, b led after %s", lost, led)
		}
		if s := a.Stats(); s.Failures < 2 {
			t.Errorf("failures: %+v", s)
		}
		// Nothing to release: the lease of b stays.
		if err := a.Release(t.Context()); err != nil || !b.Leading() {
			t.Errorf("release: %v", err)
		}
	})
}

// A short storage failure, or a lost answer, does not move the leader.
func TestLeaderSurvivesShortFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := &objstoretest.Faulty{Store: newStore(t)}
		a := candidate(t, st, "a")
		// The answer to the first write is lost: a finds its own lease.
		st.SetLose(func(string, string) error { return objstoretest.ErrInjected })
		go func() {
			time.Sleep(every / 2)
			st.SetLose(nil)
		}()
		acquire(t, a, ttl)
		ctx, cancel := context.WithCancel(t.Context())
		done := hold(ctx, a)
		for range 3 {
			st.SetFail(func(string, string) error { return objstoretest.ErrInjected })
			time.Sleep(4 * time.Second)
			st.SetFail(nil)
			time.Sleep(ttl)
			st.SetLose(func(string, string) error { return objstore.ErrConflict })
			time.Sleep(every)
			st.SetLose(nil)
			time.Sleep(ttl)
			if s := a.Stats(); !s.Leading || s.Epoch != 1 {
				t.Fatalf("after a short failure: %+v", s)
			}
		}
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

func TestLeaseOfNewerVersion(t *testing.T) {
	st := newStore(t)
	a := candidate(t, st, "a")
	for _, data := range []string{`{"version":2}`, `no JSON`} {
		if _, err := st.Put(t.Context(), a.key, []byte(data)); err != nil {
			t.Fatal(err)
		}
		if ok, err := a.try(t.Context()); ok || err == nil {
			t.Errorf("%s: took it: %v", data, err)
		}
	}
	if _, err := New(st, "default", "main", "a/b", "boot", timing); err == nil {
		t.Error("a bad instance id is good")
	}
}

// Both backends have the conditional writes that the election needs.
func TestBackends(t *testing.T) {
	for name, open := range objstoretest.Backends(t) {
		t.Run(name, func(t *testing.T) {
			st := open()
			a, b := candidate(t, st, "a"), candidate(t, st, "b")
			if ok, err := a.try(t.Context()); !ok || err != nil {
				t.Fatalf("a: %v %v", ok, err)
			}
			if ok, err := b.try(t.Context()); ok || err != nil {
				t.Fatalf("b: %v %v", ok, err)
			}
			if err := a.renew(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := a.Release(t.Context()); err != nil {
				t.Fatal(err)
			}
			if ok, err := b.try(t.Context()); !ok || err != nil {
				t.Fatalf("b after the release: %v %v", ok, err)
			}
		})
	}
}

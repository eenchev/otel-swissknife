package leader

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
)

// writes calls all writes of st, and returns their errors.
func writes(ctx context.Context, st objstore.Store) map[string]error {
	out := map[string]error{}
	_, out["put"] = st.Put(ctx, "k/put", []byte("x"))
	o, err := st.Create(ctx, "k/create", []byte("x"))
	out["create"] = err
	_, out["replace"] = st.Replace(ctx, "k/create", []byte("y"), o.ETag)
	out["delete"] = st.Delete(ctx, "k/create")
	return out
}

// A leader that sleeps longer than its lease, as a paused process does,
// cannot write when it wakes up, also before it finds out that it lost.
func TestFence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := newStore(t)
		a, b := candidate(t, st, "a"), candidate(t, st, "b")
		acquire(t, a, time.Second)
		for op, err := range writes(t.Context(), a.Fence(st)) {
			if err != nil {
				t.Errorf("%s of the leader: %v", op, err)
			}
		}
		acquire(t, b, time.Minute) // a does not renew
		for op, err := range writes(t.Context(), a.Fence(st)) {
			if !errors.Is(err, ErrLost) {
				t.Errorf("%s of the old leader: %v", op, err)
			}
		}
		if data, _, err := a.Fence(st).Get(t.Context(), "k/put", 10); err != nil || string(data) != "x" {
			t.Errorf("read of the old leader: %q %v", data, err)
		}
	})
}

// A write that hangs ends before a standby can lead.
func TestFenceEndsSlowWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := newStore(t)
		slow := &objstoretest.Faulty{Store: st, Delay: time.Hour}
		a := candidate(t, st, "a")
		acquire(t, a, time.Second)
		for op, write := range map[string]func(objstore.Store) error{
			"put": func(s objstore.Store) error {
				_, err := s.Put(t.Context(), "late", nil)
				return err
			},
			"delete": func(s objstore.Store) error { return s.Delete(t.Context(), "late") },
		} {
			start := time.Now()
			if err := write(a.Fence(slow)); err == nil {
				t.Errorf("%s: a write after the lease", op)
			}
			if d := time.Since(start); d >= ttl {
				t.Errorf("%s: it ended after %s, a standby can lead after %s", op, d, ttl)
			}
		}
		if _, err := st.Head(t.Context(), "late"); !errors.Is(err, objstore.ErrNotFound) {
			t.Errorf("the late write is in the storage: %v", err)
		}
	})
}

// Two and four candidates with random pauses and storage failures: at no
// time two of them lead.
func TestNeverTwoLeaders(t *testing.T) {
	for _, n := range []int{2, 4} {
		synctest.Test(t, func(t *testing.T) {
			st := newStore(t)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Minute)
			// No write must run when the test removes the folder of st.
			var wg sync.WaitGroup
			defer wg.Wait()
			defer cancel()
			all := make([]*Elector, 0, n)
			terms := make(chan struct{}, 100000)
			for i := range n {
				own := &objstoretest.Faulty{Store: st}
				e := candidate(t, own, string(rune('a'+i)))
				all = append(all, e)
				// Each candidate loses its own way to the storage at its own times.
				wg.Go(func() {
					for sleep(ctx, time.Duration(20+13*i)*time.Second) == nil {
						own.SetFail(func(string, string) error { return objstoretest.ErrInjected })
						_ = sleep(ctx, time.Duration(8+4*i)*time.Second)
						own.SetFail(nil)
						own.SetDelay(time.Duration(i*400) * time.Millisecond)
					}
				})
				wg.Go(func() {
					for e.Acquire(ctx) == nil {
						terms <- struct{}{}
						_ = e.Hold(ctx)
					}
				})
			}
			led, looks := 0, 0
			for ; ctx.Err() == nil; looks++ {
				now := 0
				for _, e := range all {
					if e.Leading() {
						now++
					}
				}
				if now > 1 {
					t.Fatalf("%d leaders of %d", now, n)
				}
				led += now
				_ = sleep(ctx, 50*time.Millisecond)
			}
			t.Logf("%d candidates: %d terms, a leader in %d%% of the time", n, len(terms), 100*led/looks)
			if len(terms) < 3 || led*2 < looks {
				t.Error("the election stands still")
			}
		})
	}
}

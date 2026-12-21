package cached

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

var errDown = errors.New("storage down")

func TestTTLAndErrors(t *testing.T) {
	c := Value[int]{TTL: time.Second}
	n, fail := 0, true
	load := func(context.Context) (int, error) {
		n++
		if fail {
			return 0, errDown
		}
		return n, nil
	}
	now := time.Now()
	get := func(at time.Duration, want int, wantOK bool, wantErr error, reads int) {
		t.Helper()
		v, ok, err := c.Get(t.Context(), now.Add(at), load)
		if v != want || ok != wantOK || !errors.Is(err, wantErr) || n != reads {
			t.Errorf("at %s: %d %v %v after %d reads, want %d %v %v after %d", at, v, ok, err, n, want, wantOK, wantErr, reads)
		}
	}
	get(0, 0, false, errDown, 1)
	get(time.Millisecond, 0, false, errDown, 1) // a failed read also waits for the TTL
	fail = false
	get(2*time.Second, 2, true, nil, 2)
	get(2500*time.Millisecond, 2, true, nil, 2)
	fail = true
	get(4*time.Second, 2, true, errDown, 3) // the old value stays, with the error
	c.Forget()
	fail = false
	get(4*time.Second, 4, true, nil, 4)
}

// A caller that goes away does not stop the read for the others.
func TestCanceledCaller(t *testing.T) {
	c := Value[int]{TTL: time.Minute}
	release := make(chan struct{})
	load := func(ctx context.Context) (int, error) {
		<-release
		return 7, ctx.Err()
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, ok, err := c.Get(ctx, time.Now(), load); ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("ok %v, err %v", ok, err)
	}
	close(release)
	if v, ok, err := c.Get(t.Context(), time.Now(), load); v != 7 || !ok || err != nil {
		t.Errorf("%d %v %v, want the value of the first read", v, ok, err)
	}
}

func TestSlowRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := Value[int]{TTL: time.Second}
		var reads atomic.Int32
		slow := func(ctx context.Context) (int, error) {
			n := int(reads.Add(1))
			if n > 1 {
				<-ctx.Done()
				return 0, ctx.Err()
			}
			return n, nil
		}
		if v, _, _ := c.Get(t.Context(), time.Now(), slow); v != 1 {
			t.Fatal("no first value")
		}
		time.Sleep(2 * time.Second)
		start := time.Now()
		var wg sync.WaitGroup
		for range 50 {
			wg.Go(func() {
				if v, ok, _ := c.Get(t.Context(), time.Now(), slow); v != 1 || !ok {
					t.Errorf("value %d %v, want the old one", v, ok)
				}
			})
		}
		wg.Wait()
		if took := time.Since(start); took > patience || reads.Load() != 2 {
			t.Errorf("50 callers took %s and %d reads", took, reads.Load())
		}
		time.Sleep(loadTimeout) // the read ends
		if _, ok, err := c.Get(t.Context(), start.Add(time.Millisecond), slow); !ok || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("after the timeout: %v %v", ok, err)
		}
	})
}

// A read that started before a write does not hide the write.
func TestForgetDuringRead(t *testing.T) {
	c := Value[string]{TTL: time.Minute}
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = c.Get(context.Background(), time.Now(), func(context.Context) (string, error) {
			close(started)
			<-release
			return "before", nil
		})
	}()
	<-started
	c.Forget()
	after := func(context.Context) (string, error) { return "after", nil }
	if v, _, _ := c.Get(t.Context(), time.Now(), after); v != "after" {
		t.Errorf("got %q", v)
	}
	close(release)
	<-done
	if v, _, _ := c.Get(t.Context(), time.Now(), after); v != "after" {
		t.Errorf("the old read came back: %q", v)
	}
}

// A caller that waits for the first value gets one, also when Forget lets
// that read go.
func TestForgetFirstRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := Value[int]{TTL: time.Minute}
		release := make(chan struct{})
		var n atomic.Int32
		load := func(context.Context) (int, error) {
			if n.Add(1) == 1 {
				<-release
				return 1, nil
			}
			return 2, nil
		}
		var wg sync.WaitGroup
		wg.Go(func() {
			if v, ok, err := c.Get(t.Context(), time.Now(), load); v != 2 || !ok || err != nil {
				t.Errorf("%d %v %v, want the value of the second read", v, ok, err)
			}
		})
		synctest.Wait()
		c.Forget()
		close(release)
		wg.Wait()
	})
}

package par

import (
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestEach(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var now, most atomic.Int32
		var done [10]atomic.Bool
		start := time.Now()
		Each(10, 5, func(i int) {
			n := now.Add(1)
			for m := most.Load(); n > m; m = most.Load() {
				most.CompareAndSwap(m, n)
			}
			time.Sleep(time.Second)
			now.Add(-1)
			done[i].Store(true)
		})
		if most.Load() != 5 || time.Since(start) != 2*time.Second {
			t.Errorf("at most %d calls at the same time, in %s; want 5 in 2s", most.Load(), time.Since(start))
		}
		for i := range done {
			if !done[i].Load() {
				t.Errorf("no call for %d", i)
			}
		}
	})
	Each(0, 0, func(int) { t.Error("a call for nothing") })
}

package opstat

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestVec(t *testing.T) {
	var v Vec
	if len(v.Points()) != 0 {
		t.Fatal("points without an operation")
	}
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			v.Observe(3*time.Millisecond, "get", OK)
			v.Observe(time.Minute, "get", Error)
		})
	}
	wg.Wait()
	ps := v.Points()
	if len(ps) != 2 || ps[0].Labels[1] != Error || ps[1].Labels[1] != OK {
		t.Fatalf("points %+v", ps)
	}
	if ps[0].Count != 50 || ps[0].Sum != 3000 || ps[0].Buckets[len(Bounds)] != 50 {
		t.Errorf("slow operations %+v", ps[0])
	}
	if ps[1].Buckets[1] != 50 || ps[1].Last.IsZero() {
		t.Errorf("fast operations %+v", ps[1])
	}
	ps[1].Buckets[1] = 0
	if v.Points()[1].Buckets[1] != 50 {
		t.Error("Points gives the live buckets, not a copy")
	}
}

// A duration equal to a bound is in the bucket of the bound (le).
func TestBound(t *testing.T) {
	var v Vec
	v.Observe(time.Millisecond, "x")
	if v.Points()[0].Buckets[0] != 1 {
		t.Errorf("buckets %v", v.Points()[0].Buckets)
	}
}

func TestResult(t *testing.T) {
	if Result(nil) != OK || Result(errors.New("x")) != Error {
		t.Error("result")
	}
}

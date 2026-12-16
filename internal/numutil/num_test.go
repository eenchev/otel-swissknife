package numutil

import (
	"math"
	"testing"
)

func TestConversions(t *testing.T) {
	if U64(-5) != 0 || U64(7) != 7 {
		t.Fatal("U64")
	}
	if I64(math.MaxUint64) != math.MaxInt64 || I64(9) != 9 {
		t.Fatal("I64")
	}
}

func TestRandomRanges(t *testing.T) {
	seen := map[int]bool{}
	var sum float64
	for range 10000 {
		f := Float64()
		if f < 0 || f >= 1 {
			t.Fatalf("Float64 out of range: %v", f)
		}
		sum += f
		n := IntN(5)
		if n < 0 || n >= 5 {
			t.Fatalf("IntN out of range: %d", n)
		}
		seen[n] = true
	}
	if len(seen) != 5 {
		t.Fatalf("IntN covered %d of 5 values", len(seen))
	}
	if mean := sum / 10000; mean < 0.45 || mean > 0.55 {
		t.Fatalf("Float64 mean %v", mean)
	}
}

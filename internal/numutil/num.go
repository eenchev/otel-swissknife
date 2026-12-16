// Package numutil holds checked integer conversions and a small, fast,
// non-cryptographic random source for sampling, jitter and test data.
package numutil

import (
	"math"
	"sync/atomic"
	"time"
)

// U64 converts n to uint64; negative values become 0.
func U64(n int64) uint64 {
	if n < 0 {
		return 0
	}
	return uint64(n)
}

// I64 converts n to int64, capped at math.MaxInt64.
func I64(n uint64) int64 {
	if n > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(n)
}

// state is a splitmix64 counter; any value is a valid state.
var state atomic.Uint64

func init() { state.Store(U64(time.Now().UnixNano())) }

// Uint64 returns a pseudo-random number (splitmix64). It is safe for
// concurrent use and is not suitable for anything security related.
func Uint64() uint64 {
	z := state.Add(0x9e3779b97f4a7c15)
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

// Float64 returns a pseudo-random number in [0, 1).
func Float64() float64 { return float64(Uint64()>>11) / (1 << 53) }

// IntN returns a pseudo-random number in [0, n); n must be > 0.
func IntN(n int) int { return int(I64(Uint64() % U64(int64(n)))) }

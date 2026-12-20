package spanmetrics

import (
	"math"
	"slices"
	"sort"
)

// maxScale is the start scale of an exponential histogram, as in the
// Collector.
const maxScale = 20

// ExpHistogram is an OTLP exponential histogram of positive values.
// Bucket i holds the values in (base^(offset+i), base^(offset+i+1)], with
// base = 2^(2^-scale).
type ExpHistogram struct {
	Scale     int      `json:"scale"`
	ZeroCount uint64   `json:"zero_count"`
	Offset    int      `json:"offset"`
	Counts    []uint64 `json:"counts"`
}

// explicitCounts counts the values per bucket, each weights[i] times; a
// value equal to a bound is in that bound's bucket.
func explicitCounts(values []float64, weights []uint64, bounds []float64) []uint64 {
	out := make([]uint64, len(bounds)+1)
	for i, v := range values {
		out[sort.SearchFloat64s(bounds, v)] += weights[i]
	}
	return out
}

// explicitQuantile estimates a quantile by linear interpolation in its
// bucket, as Prometheus histogram_quantile does. A quantile in the
// overflow bucket is the highest bound.
func explicitQuantile(bounds []float64, counts []uint64, q float64) float64 {
	var total uint64
	for _, c := range counts {
		total += c
	}
	if total == 0 {
		return 0
	}
	rank := q * float64(total)
	var cum, lower float64
	for i, c := range counts {
		if i >= len(bounds) {
			return lower
		}
		if c > 0 && cum+float64(c) >= rank {
			return lower + (bounds[i]-lower)*(rank-cum)/float64(c)
		}
		cum += float64(c)
		lower = bounds[i]
	}
	return lower
}

// expIndex is the bucket index of a positive value at a scale.
func expIndex(v float64, scale int) int {
	return int(math.Ceil(math.Ldexp(math.Log2(v), scale))) - 1
}

// expBound is the lower bound of a bucket.
func expBound(idx, scale int) float64 {
	return math.Exp2(math.Ldexp(float64(idx), -scale))
}

// newExpHistogram makes a histogram with at most maxSize buckets, each
// value counted weights[i] times: it lowers the scale until the values
// fit.
func newExpHistogram(values []float64, weights []uint64, maxSize int) *ExpHistogram {
	h := &ExpHistogram{Scale: maxScale}
	var idx []int
	var ws []uint64
	for i, v := range values {
		if v <= 0 {
			h.ZeroCount += weights[i]
			continue
		}
		idx = append(idx, expIndex(v, maxScale))
		ws = append(ws, weights[i])
	}
	if len(idx) == 0 {
		h.Scale = 0 // as the Collector: no value gave a scale
		return h
	}
	lo, hi := slices.Min(idx), slices.Max(idx)
	shift := 0
	for (hi>>shift)-(lo>>shift)+1 > maxSize {
		shift++
	}
	h.Scale -= shift
	h.Offset = lo >> shift
	h.Counts = make([]uint64, (hi>>shift)-h.Offset+1)
	for j, i := range idx {
		h.Counts[(i>>shift)-h.Offset] += ws[j]
	}
	return h
}

// quantile estimates a quantile by linear interpolation in its bucket.
func (h *ExpHistogram) quantile(q float64) float64 {
	total := h.ZeroCount
	for _, c := range h.Counts {
		total += c
	}
	if total == 0 {
		return 0
	}
	rank := q * float64(total)
	cum := float64(h.ZeroCount)
	if rank <= cum {
		return 0
	}
	for i, c := range h.Counts {
		if c == 0 || cum+float64(c) < rank {
			cum += float64(c)
			continue
		}
		lower, upper := expBound(h.Offset+i, h.Scale), expBound(h.Offset+i+1, h.Scale)
		return lower + (upper-lower)*(rank-cum)/float64(c)
	}
	return expBound(h.Offset+len(h.Counts), h.Scale)
}

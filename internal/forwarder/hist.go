package forwarder

import (
	"math"
	"slices"
	"sync/atomic"

	"google.golang.org/protobuf/proto"
)

// Bucket upper bounds for the destination histograms.
var (
	LatencyBounds = []float64{ // seconds
		0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60,
	}
	PayloadBounds = []float64{ // bytes
		256, 1 << 10, 4 << 10, 16 << 10, 64 << 10, 256 << 10, 1 << 20, 4 << 20, 16 << 20, 64 << 20,
	}
	BatchBounds = []float64{ // items per request
		1, 2, 5, 10, 20, 50, 100, 200, 500, 1000, 2000, 5000, 10000,
	}
)

// histogram counts observations in fixed buckets; the last bucket is
// +Inf. Safe for concurrent use.
type histogram struct {
	bounds []float64
	counts []atomic.Uint64
	sum    atomic.Uint64 // the sum, as float64 bits
}

func newHistogram(bounds []float64) *histogram {
	return &histogram{bounds: bounds, counts: make([]atomic.Uint64, len(bounds)+1)}
}

func (h *histogram) observe(v float64) {
	i := 0
	for i < len(h.bounds) && v > h.bounds[i] {
		i++
	}
	h.counts[i].Add(1)
	for {
		old := h.sum.Load()
		if h.sum.CompareAndSwap(old, f64bits(f64frombits(old)+v)) {
			return
		}
	}
}

// Histogram is a snapshot: per-bucket (not cumulative) counts, the last
// for values above every bound, and estimated percentiles.
type Histogram struct {
	Bounds []float64 `json:"bounds"`
	Counts []uint64  `json:"counts"`
	Count  uint64    `json:"count"`
	Sum    float64   `json:"sum"`
	P50    float64   `json:"p50"`
	P95    float64   `json:"p95"`
	P99    float64   `json:"p99"`
}

func (h *histogram) snapshot() Histogram {
	s := Histogram{Bounds: h.bounds, Counts: make([]uint64, len(h.counts)), Sum: f64frombits(h.sum.Load())}
	for i := range h.counts {
		s.Counts[i] = h.counts[i].Load()
		s.Count += s.Counts[i]
	}
	s.quantiles()
	return s
}

func (s *Histogram) quantiles() {
	s.P50, s.P95, s.P99 = s.Quantile(0.5), s.Quantile(0.95), s.Quantile(0.99)
}

// plus is the sum of two histograms with the same bounds. A histogram
// without buckets, or with other bounds (of another version), adds nothing.
func (s Histogram) plus(o Histogram) Histogram {
	if len(s.Counts) == 0 {
		s, o = o, s
	}
	s.Counts = slices.Clone(s.Counts)
	if slices.Equal(s.Bounds, o.Bounds) && len(s.Counts) == len(o.Counts) {
		for i, n := range o.Counts {
			s.Counts[i] += n
		}
		s.Count, s.Sum = s.Count+o.Count, s.Sum+o.Sum
		s.quantiles()
	}
	return s
}

// Quantile estimates the q-quantile with linear interpolation inside the
// bucket, as Prometheus's histogram_quantile does. Values above the last
// bound are reported as that bound.
func (s Histogram) Quantile(q float64) float64 {
	if s.Count == 0 {
		return 0
	}
	rank := q * float64(s.Count)
	var seen float64
	for i, c := range s.Counts {
		if c == 0 {
			continue
		}
		if seen+float64(c) >= rank {
			if i == len(s.Bounds) {
				return s.Bounds[len(s.Bounds)-1]
			}
			lo := 0.0
			if i > 0 {
				lo = s.Bounds[i-1]
			}
			return lo + (s.Bounds[i]-lo)*(rank-seen)/float64(c)
		}
		seen += float64(c)
	}
	return s.Bounds[len(s.Bounds)-1]
}

// destHists are a destination's opt-in histograms.
type destHists struct {
	latency, payload, batch *histogram
}

func newDestHists() *destHists {
	return &destHists{newHistogram(LatencyBounds), newHistogram(PayloadBounds), newHistogram(BatchBounds)}
}

// DestHistograms is the JSON view: send latency in seconds (each
// attempt), payload bytes and items per request (each request sent).
type DestHistograms struct {
	Latency Histogram `json:"latency_seconds"`
	Payload Histogram `json:"payload_bytes"`
	Batch   Histogram `json:"batch_items"`
}

func (h *DestHistograms) plus(o *DestHistograms) *DestHistograms {
	return &DestHistograms{h.Latency.plus(o.Latency), h.Payload.plus(o.Payload), h.Batch.plus(o.Batch)}
}

func (h *destHists) snapshot() *DestHistograms {
	return &DestHistograms{h.latency.snapshot(), h.payload.snapshot(), h.batch.snapshot()}
}

func f64bits(f float64) uint64     { return math.Float64bits(f) }
func f64frombits(b uint64) float64 { return math.Float64frombits(b) }

// size is the payload's protobuf size: the bytes as received, the shared
// encoding (made now if needed; the senders use it later), or computed.
func (p *Payload) size() int {
	if p.Raw != nil || p.enc != nil {
		if b, err := p.protobuf(); err == nil {
			return len(b)
		}
	}
	return proto.Size(p.message())
}

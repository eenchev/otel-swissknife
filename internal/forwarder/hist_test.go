package forwarder

import (
	"math"
	"sync"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/config"
)

func TestHistogram(t *testing.T) {
	h := newHistogram([]float64{1, 2, 4})
	var wg sync.WaitGroup
	for _, v := range []float64{0.5, 1.5, 1.5, 3, 100} {
		wg.Go(func() { h.observe(v) })
	}
	wg.Wait()
	s := h.snapshot()
	if s.Count != 5 || s.Sum != 106.5 || s.Counts[0] != 1 || s.Counts[1] != 2 || s.Counts[2] != 1 || s.Counts[3] != 1 {
		t.Fatalf("snapshot %+v", s)
	}
	// Rank 2.5 of 5 is in (1, 2], 1.5 of its 2 values in: 1 + 1*1.5/2.
	if s.P50 != 1.75 || s.P99 != 4 {
		t.Errorf("p50 %v p99 %v", s.P50, s.P99)
	}
	if q := s.Quantile(0.1); math.Abs(q-0.5) > 1e-9 {
		t.Errorf("p10 %v", q)
	}
	if (Histogram{Bounds: []float64{1}, Counts: []uint64{0, 0}}).Quantile(0.5) != 0 {
		t.Error("empty")
	}
}

func TestDestinationHistograms(t *testing.T) {
	m, err := NewManager("async", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	m.SetHistograms(true, true)
	if _, err := m.Add(config.Destination{Name: "hole", Type: config.TypeBlackhole}); err != nil {
		t.Fatal(err)
	}
	d := m.dests["hole"]
	p := &Payload{Raw: make([]byte, 300), Items: 7}
	d.record(p, d.sendOnce(p, 1))
	h := d.status().Histograms
	if h == nil || h.Latency.Count != 1 || h.Batch.Counts[3] != 1 || h.Payload.Counts[1] != 1 || !m.ExportHistograms() {
		t.Fatalf("histograms %+v", h)
	}
	m.SetHistograms(false, true)
	if d.status().Histograms != nil || m.ExportHistograms() {
		t.Error("still on")
	}
}

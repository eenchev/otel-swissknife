package procstat

import (
	"testing"
	"time"
)

func value(t *testing.T, name string) float64 {
	t.Helper()
	for _, s := range Read() {
		if s.Name == name {
			return s.Value
		}
	}
	t.Fatalf("no metric %s", name)
	return 0
}

// The CPU time grows with the work, also when no GC cycle runs.
func TestCPUWithoutGC(t *testing.T) {
	before, cycles := value(t, "process_cpu_seconds_total"), value(t, "go_gc_cycles_total")
	n := 0
	for start := time.Now(); time.Since(start) < 100*time.Millisecond; {
		n++
	}
	if value(t, "go_gc_cycles_total") != cycles {
		t.Skip("a GC cycle ran")
	}
	if after := value(t, "process_cpu_seconds_total"); after <= before {
		t.Errorf("CPU time %v -> %v after %d turns", before, after, n)
	}
}

func TestUsage(t *testing.T) {
	if u := UsageNow(); u.Goroutines < 1 || u.HeapBytes == 0 {
		t.Errorf("usage %+v", u)
	}
}

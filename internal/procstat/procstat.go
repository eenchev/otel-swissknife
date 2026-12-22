// Package procstat reads the Go runtime and process metrics, with the names
// that the Prometheus Go client uses. The proxy and the MCP server show them.
package procstat

import (
	"os"
	"runtime"
	"runtime/metrics"
	"strconv"
	"strings"
	"time"
)

var processStart = time.Now()

// Stat is one metric without labels.
type Stat struct {
	Name, Help string
	Counter    bool // else gauge
	Value      float64
}

// OnlyOnLinux are the metrics that only Linux has.
var OnlyOnLinux = []string{"process_resident_memory_bytes"}

// Read returns the metrics now.
func Read() []Stat {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	gauge := func(name, help string, v float64) Stat { return Stat{Name: name, Help: help, Value: v} }
	counter := func(name, help string, v float64) Stat { return Stat{name, help, true, v} }
	out := []Stat{
		gauge("go_goroutines", "Goroutines that exist now.", float64(runtime.NumGoroutine())),
		gauge("go_memstats_heap_alloc_bytes", "Heap bytes allocated and still in use.", float64(ms.HeapAlloc)),
		gauge("go_memstats_heap_inuse_bytes", "Heap bytes in in-use spans.", float64(ms.HeapInuse)),
		gauge("go_memstats_sys_bytes", "Bytes obtained from the system.", float64(ms.Sys)),
		counter("go_memstats_alloc_bytes_total", "Heap bytes allocated, also when freed.", float64(ms.TotalAlloc)),
		counter("go_gc_cycles_total", "Completed GC cycles.", float64(ms.NumGC)),
		gauge("process_start_time_seconds", "Start time of the process (Unix seconds).",
			float64(processStart.UnixNano())/1e9),
		counter("process_cpu_seconds_total", "CPU time that the Go runtime used (an estimate).", cpuSeconds()),
	}
	if rss, ok := residentBytes(); ok {
		out = append(out, gauge("process_resident_memory_bytes", "Resident memory size.", rss))
	}
	return out
}

// cpuSeconds is the CPU time of the process that the Go runtime estimates:
// all CPU time minus the idle time.
func cpuSeconds() float64 {
	s := []metrics.Sample{{Name: "/cpu/classes/total:cpu-seconds"}, {Name: "/cpu/classes/idle:cpu-seconds"}}
	metrics.Read(s)
	if s[0].Value.Kind() != metrics.KindFloat64 || s[1].Value.Kind() != metrics.KindFloat64 {
		return 0
	}
	return max(s[0].Value.Float64()-s[1].Value.Float64(), 0)
}

// residentBytes reads the resident memory from /proc (Linux only).
func residentBytes() (float64, bool) {
	raw, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0, false
	}
	f := strings.Fields(string(raw))
	if len(f) < 2 {
		return 0, false
	}
	pages, err := strconv.ParseFloat(f[1], 64)
	if err != nil {
		return 0, false
	}
	return pages * float64(os.Getpagesize()), true
}

// Usage is what the process uses now.
type Usage struct {
	Goroutines int `json:"goroutines"`
	// HeapBytes are the heap bytes in use; the captures in memory are in it.
	HeapBytes uint64 `json:"heap_bytes"`
	// ResidentBytes is the resident memory (Linux only).
	ResidentBytes uint64 `json:"resident_bytes,omitempty"`
}

// UsageNow reads the usage of the process.
func UsageNow() Usage {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	rss, _ := residentBytes()
	return Usage{Goroutines: runtime.NumGoroutine(), HeapBytes: ms.HeapAlloc, ResidentBytes: uint64(rss)}
}

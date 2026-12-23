//go:build !unix

package procstat

import "runtime/metrics"

// cpuSeconds is the CPU time of the process that the Go runtime estimates:
// all CPU time minus the idle time. It changes only at a GC cycle.
func cpuSeconds() float64 {
	s := []metrics.Sample{{Name: "/cpu/classes/total:cpu-seconds"}, {Name: "/cpu/classes/idle:cpu-seconds"}}
	metrics.Read(s)
	if s[0].Value.Kind() != metrics.KindFloat64 || s[1].Value.Kind() != metrics.KindFloat64 {
		return 0
	}
	return max(s[0].Value.Float64()-s[1].Value.Float64(), 0)
}

//go:build unix

package procstat

import "syscall"

// cpuSeconds is the user and system CPU time of the process. The CPU
// classes of runtime/metrics change only at a GC cycle, so that a rate of
// them goes to 0 between two cycles.
func cpuSeconds() float64 {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0
	}
	return float64(ru.Utime.Nano()+ru.Stime.Nano()) / 1e9
}

// Package memlimit gives the Go runtime the memory limit of the
// container: near the limit, the garbage collector runs more often, and
// the kernel does not stop the process while garbage fills the memory.
package memlimit

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
)

// Set sets the memory limit of the Go runtime to 90% of the limit of the
// container, whose cgroup files are in root (/sys/fs/cgroup). It returns
// the limit, or 0 when it sets none: the container has no limit, or
// GOMEMLIMIT is set.
func Set(root string) int64 {
	if os.Getenv("GOMEMLIMIT") != "" {
		return 0
	}
	for _, f := range []string{"memory.max", "memory/memory.limit_in_bytes"} { // cgroup v2, v1
		b, err := os.ReadFile(filepath.Join(root, f)) //nolint:gosec // fixed names
		if err != nil {
			continue
		}
		// No limit is "max" in v2, and a number near 2^63 in v1.
		n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
		if err != nil || n <= 0 || n >= 1<<50 {
			return 0
		}
		n = n / 10 * 9
		debug.SetMemoryLimit(n)
		return n
	}
	return 0
}

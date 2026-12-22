// Package opstat counts the internal operations of this process: the
// requests to the shared storage, the tasks and the commands of the control
// plane, and the API requests. The self-metrics show the counts in the
// groups shared_storage, control_plane and api (docs/self-metrics.md).
//
// The counts are for the whole process, as the ones of the ingestion
// boundary. The packages that work do not need a metrics object. The label
// values are always from a closed list: no ids, keys or paths.
package opstat

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Bounds are the upper bounds of the duration buckets, in seconds.
var Bounds = []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}

// The results of an operation.
const (
	OK    = "ok"
	Error = "error"
)

// Result is OK without an error, else Error.
func Result(err error) string {
	if err != nil {
		return Error
	}
	return OK
}

// Point is the state of one label set.
type Point struct {
	Labels []string // the label values, in the order of Observe
	Count  uint64
	Sum    float64 // seconds
	// Buckets are the counts by bucket (not cumulative); the last one is
	// above all bounds.
	Buckets []uint64
	// Last is when the label set was last observed.
	Last time.Time
}

// Vec counts operations and their durations by label values. The zero
// value is ready.
type Vec struct {
	mu sync.Mutex
	m  map[string]*Point
}

// Observe counts one operation that took d.
func (v *Vec) Observe(d time.Duration, labels ...string) {
	key := strings.Join(labels, "\x00")
	i, _ := slices.BinarySearch(Bounds, d.Seconds())
	v.mu.Lock()
	defer v.mu.Unlock()
	p := v.m[key]
	if p == nil {
		if v.m == nil {
			v.m = map[string]*Point{}
		}
		p = &Point{Labels: slices.Clone(labels), Buckets: make([]uint64, len(Bounds)+1)}
		v.m[key] = p
	}
	p.Count++
	p.Sum += d.Seconds()
	p.Buckets[i]++
	p.Last = time.Now()
}

// Points returns a copy of all label sets, in the order of the labels.
func (v *Vec) Points() []Point {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make([]Point, 0, len(v.m))
	for _, p := range v.m {
		c := *p
		c.Buckets = slices.Clone(p.Buckets)
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b Point) int { return slices.Compare(a.Labels, b.Labels) })
	return out
}

// Task runs one round of a periodic task and counts it.
func Task(ctx context.Context, name string, fn func() error) error {
	start := time.Now()
	err := fn()
	d := time.Since(start)
	Tasks.Observe(d, name, Result(err))
	slog.DebugContext(ctx, "task done", "task", name, "result", Result(err), "duration", d)
	return err
}

// The operations of this process.
var (
	// Storage are the shared-storage requests: op, result.
	Storage Vec
	// StorageRead are the object bytes that came from the storage.
	StorageRead atomic.Uint64
	// StorageWritten are the object bytes that went to the storage.
	StorageWritten atomic.Uint64
	// StorageInFlight are the requests that run now.
	StorageInFlight atomic.Int64
	// Tasks are the periodic tasks of the control plane: task, result.
	Tasks Vec
	// Commands are the commands of Main, where they run: kind, status.
	Commands Vec
	// Preflights are the checks of the settings candidates: result.
	Preflights Vec
	// Publishes are the settings that Main published: role, result.
	Publishes Vec
	// API are the API requests: area, method, code.
	API Vec
)

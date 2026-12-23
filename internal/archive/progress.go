package archive

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/par"
)

// Progress is the backlog of the stream of one ingestor boot in one
// partition, as the ingestor tells it in its status. The names are short: a
// status can have it for each partition.
type Progress struct {
	Partition  int    `json:"p"`
	Checkpoint uint64 `json:"cp"`
	Segments   int    `json:"seg,omitempty"`
	Events     int    `json:"ev,omitempty"`
	Bytes      int64  `json:"by,omitempty"`
	// Oldest is when the oldest pending event arrived.
	Oldest time.Time `json:"old,omitzero"`
}

// Backlog is p as the backlog of stream s.
func (p Progress) Backlog(s Stream) Backlog {
	return Backlog{
		Stream: s, Checkpoint: p.Checkpoint, Segments: p.Segments, Events: p.Events, Bytes: p.Bytes, Oldest: p.Oldest,
	}
}

// Pending reports whether a segment waits after seq.
func (b Backlog) Pending(seq uint64) bool {
	return b.More || b.Checkpoint+uint64(b.Segments) > seq //nolint:gosec // a count
}

// maxRuns is the most runs that the writer keeps of one partition.
const maxRuns = 256

// run is what the writer keeps of n committed segments, up to the seq last.
type run struct {
	last   uint64
	n      int
	events int
	bytes  int64
	first  time.Time
}

// tail is the committed segments of one partition that the analyzers did
// not process at the last look.
type tail struct {
	mu   sync.Mutex
	runs []run
	// width is the most segments of one run: 1 until there are maxRuns.
	width int
	last  uint64 // the last committed seq
	cp    uint64 // the checkpoint at the last look
}

// add notes the committed segment of m. With more than maxRuns runs, their
// width doubles: a checkpoint inside a run then counts the whole run, less than
// 1% of the backlog.
func (t *tail) add(m Manifest) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.last = m.Last
	t.join(run{m.Last, 1, telemetry(m.Signals), m.Bytes, m.FirstReceived})
	if len(t.runs) > maxRuns {
		old := t.runs
		t.runs, t.width = make([]run, 0, maxRuns+1), 2*t.width
		for _, r := range old {
			t.join(r)
		}
	}
}

// join adds r to the last run, or after it when that one is full.
func (t *tail) join(r run) {
	t.width = max(t.width, 1)
	if i := len(t.runs) - 1; i >= 0 && t.runs[i].n+r.n <= t.width {
		l := &t.runs[i]
		l.last, l.n, l.events, l.bytes = r.last, l.n+r.n, l.events+r.events, l.bytes+r.bytes
		if r.first.Before(l.first) { // two segments at the same time can be in another order
			l.first = r.first
		}
		return
	}
	t.runs = append(t.runs, r)
}

// waits reports whether segments wait after the checkpoint of the last look.
func (t *tail) waits() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.last > t.cp
}

// moved notes the checkpoint cp.
func (t *tail) moved(cp uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cp = max(t.cp, cp)
	n := 0
	for n < len(t.runs) && t.runs[n].last <= t.cp {
		n++
	}
	if t.runs = append(t.runs[:0], t.runs[n:]...); len(t.runs) == 0 {
		t.width = 1
	}
}

// progress is the backlog of partition p; ok is false before its first
// segment.
func (t *tail) progress(p int) (out Progress, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	out = Progress{Partition: p, Checkpoint: t.cp}
	if t.last > t.cp {
		out.Segments = int(t.last - t.cp) //nolint:gosec // a count
	}
	for i, r := range t.runs {
		out.Events += r.events
		out.Bytes += r.bytes
		if i == 0 || r.first.Before(out.Oldest) {
			out.Oldest = r.first
		}
	}
	out.Oldest = out.Oldest.Truncate(time.Millisecond)
	return out, t.last > 0
}

// Progress returns the backlog of the writer in each partition that it
// wrote to. It reads only the checkpoints of the partitions with a backlog.
// After an error, the backlog of a partition has the last known checkpoint:
// it can be too large, but not too small.
func (w *Writer) Progress(ctx context.Context) ([]Progress, error) {
	var todo []*wpart
	for _, wp := range w.parts {
		if wp.tail.waits() {
			todo = append(todo, wp)
		}
	}
	errs := make([]error, len(todo))
	par.Each(len(todo), ioParallel, func(i int) {
		cp, err := w.a.Checkpoint(ctx, todo[i].p, w.id)
		if err != nil {
			errs[i] = err
			return
		}
		todo[i].tail.moved(cp.Seq)
	})
	out := []Progress{}
	for _, wp := range w.parts {
		if p, ok := wp.tail.progress(wp.p); ok {
			out = append(out, p)
		}
	}
	return out, errors.Join(errs...)
}

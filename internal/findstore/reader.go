package findstore

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/cached"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
)

// The states of the findings of a partition on Main.
const (
	// StateOK: the committed snapshot is read, and the analyzer keeps up.
	StateOK = "ok"
	// StateEmpty: no analyzer committed findings for the partition yet.
	StateEmpty = "empty"
	// StateStale: segments wait after the snapshot, and no commit came for
	// longer than the stale time. The findings are old.
	StateStale = "stale"
	// StateMissing: the commit points to a snapshot that is gone, or the
	// storage cannot be read. The partition has no findings on Main; it
	// does not count as zero.
	StateMissing = "missing"
	// StateBad: the snapshot does not decode.
	StateBad = "bad"
)

// Position is the progress of one stream of a partition.
type Position struct {
	archive.Stream
	// Mark is the last seq that the committed findings have.
	Mark uint64 `json:"mark"`
	// Checkpoint is the last seq of the checkpoint of the stream. It can
	// be behind Mark for a short time: the analyzer commits the findings
	// before it moves the checkpoints.
	Checkpoint uint64 `json:"checkpoint"`
	// Waiting: committed segments after Mark wait for the analyzer.
	Waiting bool `json:"waiting"`
}

// Partition is what Main knows of the findings of one partition.
type Partition struct {
	Partition int    `json:"partition"`
	State     string `json:"state"`
	Error     string `json:"error,omitempty"`
	// Analyzer and Epoch are the holder that wrote the commit record.
	Analyzer archive.Instance `json:"analyzer"`
	Epoch    uint64           `json:"epoch"`
	// Committed is the time of the snapshot; zero before the first commit.
	Committed time.Time  `json:"committed,omitzero"`
	Claimed   time.Time  `json:"claimed,omitzero"`
	Positions []Position `json:"positions"`
	// Usage tells how full the detectors of the partition are.
	Usage  *Usage `json:"usage,omitempty"`
	Resets uint64 `json:"duplicate_window_resets"`
}

// Reader reads the committed findings of all partitions for Main. It
// keeps the decoded snapshots by key: a snapshot never changes.
type Reader struct {
	st     objstore.Store
	ar     *archive.Archive
	prefix string
	// StaleAfter is how long the findings of a partition with waiting
	// segments can go without a commit before they are stale.
	StaleAfter time.Duration
	last       cached.Value[reading]
	// cacheMu guards cache: the partitions are read in parallel.
	cacheMu sync.Mutex
	cache   map[int]decoded
}

// readTTL is how long a read stays current.
const readTTL = 5 * time.Second

// readParallel is the most partitions read at the same time.
const readParallel = 8

// reading is one read of all partitions.
type reading struct {
	parts []Partition
	sets  []*pipeline.Detectors
}

type decoded struct {
	key   string
	det   *pipeline.Detectors
	usage Usage
}

// NewReader returns a reader of the findings of tenant.
func NewReader(st objstore.Store, ar *archive.Archive, tenant string) (*Reader, error) {
	if err := objstore.CheckPart("tenant", tenant); err != nil {
		return nil, err
	}
	return &Reader{
		st: st, ar: ar, prefix: Prefix(tenant), StaleAfter: 2 * time.Minute, last: cached.Value[reading]{TTL: readTTL},
		cache: map[int]decoded{},
	}, nil
}

// Read returns the state of each partition and the detector sets of the
// partitions with findings (ok or stale).
func (r *Reader) Read(ctx context.Context, now time.Time) ([]Partition, []*pipeline.Detectors) {
	got, ok, _ := r.last.Get(ctx, now, func(ctx context.Context) (reading, error) { return r.read(ctx, now), nil })
	if !ok { // only the end of ctx: the caller is gone
		return []Partition{}, nil
	}
	return got.parts, got.sets
}

func (r *Reader) read(ctx context.Context, now time.Time) reading {
	parts := make([]Partition, r.ar.Partitions())
	dets := make([]*pipeline.Detectors, len(parts))
	sem := make(chan struct{}, readParallel)
	var wg sync.WaitGroup
	for p := range parts {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			parts[p], dets[p] = r.partition(ctx, p, now)
		})
	}
	wg.Wait()
	var sets []*pipeline.Detectors
	for _, d := range dets {
		if d != nil {
			sets = append(sets, d)
		}
	}
	return reading{parts, sets}
}

func (r *Reader) partition(ctx context.Context, p int, now time.Time) (Partition, *pipeline.Detectors) {
	out := Partition{Partition: p, Positions: []Position{}}
	c, found, snap, snapErr, err := r.commit(ctx, p)
	if err != nil {
		out.State, out.Error = StateMissing, err.Error()
		return out, nil
	}
	out.Analyzer, out.Epoch, out.Committed, out.Claimed, out.Resets = c.Analyzer, c.Epoch, c.Committed, c.Claimed, c.Resets
	waiting, err := r.positions(ctx, p, c, &out)
	if err != nil {
		out.State, out.Error = StateMissing, err.Error()
		return out, nil
	}
	if !found || c.Snapshot == "" {
		out.State = StateEmpty
		if waiting && found && now.Sub(c.Claimed) > r.StaleAfter {
			out.State = StateStale
		}
		return out, nil
	}
	switch {
	case errors.Is(snapErr, errBad):
		out.State, out.Error = StateBad, snapErr.Error()
		return out, nil
	case snapErr != nil:
		out.State, out.Error = StateMissing, snapErr.Error()
		return out, nil
	}
	out.Usage = &snap.usage
	out.State = StateOK
	if waiting && now.Sub(c.Committed) > r.StaleAfter {
		out.State = StateStale
	}
	return out, snap.det
}

// commit reads the commit record of partition p and its snapshot. The
// analyzer removes a snapshot right after the next commit: when the
// snapshot is gone, commit reads the record again. err is a failed read
// of the record, snapErr one of the snapshot.
func (r *Reader) commit(ctx context.Context, p int) (c Commit, found bool, snap decoded, snapErr, err error) {
	for range 3 {
		last := c.Snapshot
		if c, _, found, err = ReadCommit(ctx, r.st, r.prefix+PartDir(p)+"commit.json"); err != nil || c.Snapshot == "" {
			return c, found, snap, nil, err
		}
		if c.Snapshot == last {
			break // the same record: its snapshot is really gone
		}
		if snap, snapErr = r.snapshot(ctx, p, c.Snapshot); !errors.Is(snapErr, objstore.ErrNotFound) {
			break
		}
	}
	return c, found, snap, snapErr, nil
}

// positions fills the positions of the streams of partition p; true when
// segments wait after the marks.
func (r *Reader) positions(ctx context.Context, p int, c Commit, out *Partition) (bool, error) {
	streams, err := r.ar.Streams(ctx, p)
	if err != nil {
		return false, err
	}
	marks := marksOf(c.Marks)
	waiting := false
	for _, s := range streams {
		cp, err := r.ar.Checkpoint(ctx, p, s)
		if err != nil {
			return false, err
		}
		next, err := r.ar.Committed(ctx, p, s, marks[s], 1)
		if err != nil {
			return false, err
		}
		pos := Position{Stream: s, Mark: marks[s], Checkpoint: cp.Seq, Waiting: len(next) > 0}
		waiting = waiting || pos.Waiting
		out.Positions = append(out.Positions, pos)
	}
	return waiting, nil
}

// snapshot is the decoded snapshot key of partition p, from the cache
// when it is the same key.
func (r *Reader) snapshot(ctx context.Context, p int, key string) (decoded, error) {
	r.cacheMu.Lock()
	c, ok := r.cache[p]
	r.cacheMu.Unlock()
	if ok && c.key == key {
		return c, nil
	}
	snap, err := ReadSnapshot(ctx, r.st, key)
	if err != nil {
		return decoded{}, err
	}
	if snap.Partition != p {
		return decoded{}, fmt.Errorf("%w %s: it is of partition %d", errBad, key, snap.Partition)
	}
	det := pipeline.NewDetectors(1) // the snapshot has at most its share
	det.Checks.Restore(snap.Checks)
	det.PII.Restore(snap.PII)
	det.Dups.Restore(snap.Duplicates)
	det.Clock.Restore(snap.ClockSkew)
	det.Cardinality.Restore(snap.Cardinality)
	c = decoded{key: key, det: det, usage: snap.Usage}
	r.cacheMu.Lock()
	r.cache[p] = c
	r.cacheMu.Unlock()
	return c, nil
}

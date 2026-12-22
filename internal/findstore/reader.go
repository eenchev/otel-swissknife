package findstore

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/cached"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/par"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
)

// The states of the findings of a partition on Main.
const (
	// StateOK: the committed snapshot is read, and the analyzer keeps up.
	StateOK = "ok"
	// StateEmpty: no analyzer committed findings for the partition yet.
	StateEmpty = "empty"
	// StateStale: segments of a stream wait after its mark, and the mark
	// did not move for longer than the stale time. The findings are old.
	StateStale = "stale"
	// StateMissing: the commit points to a snapshot that is gone, or the
	// storage cannot be read. The partition has no findings on Main; it
	// does not count as zero.
	StateMissing = "missing"
	// StateBad: the snapshot or the commit record does not decode, or is
	// from a newer version.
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
	// Since is the start of the wait: when the mark moved last, or when the
	// oldest waiting event arrived if that is later.
	Since time.Time `json:"waiting_since,omitzero"`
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
	// Lost is the last loss of the findings of the partition.
	Lost *Loss `json:"lost,omitempty"`
}

// Reader reads the committed findings of all partitions for Main. It
// keeps the decoded snapshots by key: a snapshot never changes.
type Reader struct {
	st     objstore.Store
	ar     *archive.Archive
	prefix string
	// StaleAfter is how long the segments of a stream can wait without
	// progress before the findings of the partition are stale.
	StaleAfter time.Duration
	// Streams keeps the stream names of each partition.
	Streams archive.StreamCache
	last    cached.Value[reading]
	// cacheMu guards cache: the partitions are read in parallel.
	cacheMu sync.Mutex
	cache   map[int]decoded
}

// readTTL is how long a read stays current.
const readTTL = 5 * time.Second

// readParallel is the most partitions, and the most streams of each, read
// at the same time.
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
	par.Each(len(parts), readParallel, func(p int) { parts[p], dets[p] = r.partition(ctx, p, now) })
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
		out.State, out.Error = failedState(err), err.Error()
		return out, nil
	}
	out.Analyzer, out.Epoch, out.Committed, out.Claimed, out.Resets = c.Analyzer, c.Epoch, c.Committed, c.Claimed, c.Resets
	out.Lost = c.Lost
	since, err := r.positions(ctx, p, c, &out)
	if err != nil {
		out.State, out.Error = StateMissing, err.Error()
		return out, nil
	}
	stale := !since.IsZero() && now.Sub(since) > r.StaleAfter
	if !found || c.Snapshot == "" {
		out.State = StateEmpty
		if found && stale && now.Sub(c.Claimed) > r.StaleAfter {
			out.State = StateStale
		}
		return out, nil
	}
	if snapErr != nil {
		out.State, out.Error = failedState(snapErr), snapErr.Error()
		return out, nil
	}
	out.Usage = &snap.usage
	out.State = StateOK
	if stale {
		out.State = StateStale
	}
	return out, snap.det
}

// failedState is the state of a partition whose record gave err.
func failedState(err error) string {
	if errors.Is(err, errBad) || errors.Is(err, errNewer) {
		return StateBad
	}
	return StateMissing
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

// positions fills the positions of the streams of partition p. since is
// the start of the longest wait; zero when no segment waits. Each stream
// counts alone: the commits of the other streams do not hide a stream
// that stands still.
func (r *Reader) positions(ctx context.Context, p int, c Commit, out *Partition) (since time.Time, err error) {
	streams, err := r.Streams.Get(ctx, r.ar, p)
	if err != nil {
		return since, err
	}
	marks := make(map[archive.Stream]Mark, len(c.Marks))
	for _, m := range c.Marks {
		if m.Moved.IsZero() { // a commit of an older version
			m.Moved = c.Committed
		}
		marks[m.Stream] = m
	}
	ps, errs := make([]Position, len(streams)), make([]error, len(streams))
	par.Each(len(streams), readParallel, func(i int) {
		ps[i], errs[i] = r.position(ctx, p, marks[streams[i]], streams[i])
	})
	if err := errors.Join(errs...); err != nil {
		return since, err
	}
	out.Positions = append(out.Positions, ps...)
	for _, pos := range ps {
		if pos.Waiting && (since.IsZero() || pos.Since.Before(since)) {
			since = pos.Since
		}
	}
	return since, nil
}

// position is the position of the stream s of partition p with mark m.
func (r *Reader) position(ctx context.Context, p int, m Mark, s archive.Stream) (Position, error) {
	cp, err := r.ar.Checkpoint(ctx, p, s)
	if err != nil {
		return Position{}, err
	}
	// The segments up to the checkpoint are processed, also when the commit
	// record was lost and the mark is behind it.
	next, err := r.ar.Next(ctx, p, s, max(m.Seq, cp.Seq), 1)
	if err != nil {
		return Position{}, err
	}
	pos := Position{Stream: s, Mark: m.Seq, Checkpoint: cp.Seq, Waiting: len(next) > 0}
	if pos.Waiting {
		pos.Since = m.Moved
		if first := next[0].FirstReceived; first.After(pos.Since) {
			pos.Since = first
		}
	}
	return pos, nil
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
	snap, err := ReadSnapshot(ctx, r.st, key, p)
	if err != nil {
		return decoded{}, err
	}
	det := pipeline.NewDetectors(1) // the snapshot has at most its share
	snap.restore(det)
	c = decoded{key: key, det: det, usage: snap.Usage}
	r.cacheMu.Lock()
	r.cache[p] = c
	r.cacheMu.Unlock()
	return c, nil
}

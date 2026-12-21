// Package findstore keeps the findings of the analyzer partitions in the
// shared storage (docs/analyzer.md#durable-findings). Each held partition
// has its own detector set. A commit writes a snapshot of the set with
// the stream positions (the watermarks), then points the commit record
// of the partition to it. The commit record carries the lease epoch: a
// new holder writes it at its claim, so an older holder cannot commit
// any more.
//
// Keys, under findings/v1/<tenant>/:
//
//	p<NNN>/commit.json                  the commit record (Replace)
//	p<NNN>/snap/<epoch>-<time>.json.gz  the snapshots (Create)
package findstore

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/cardinality"
	"github.com/eenchev/otel-swissknife/internal/checks"
	"github.com/eenchev/otel-swissknife/internal/clockskew"
	"github.com/eenchev/otel-swissknife/internal/duplicates"
	"github.com/eenchev/otel-swissknife/internal/findings"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/pii"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
)

// Version is the version of the records.
const Version = 1

const (
	commitMaxBytes = 1 << 20
	// SnapshotMaxBytes is the largest snapshot that a claim reads.
	SnapshotMaxBytes = 1 << 30
	// orphanAge is the age after which a claim removes a snapshot that no
	// commit record points to: a commit that failed half way left it.
	orphanAge = time.Hour
)

// errBad marks a snapshot that does not decode.
var errBad = errors.New("bad findings snapshot")

// Mark is the watermark of one stream: the last seq that the findings
// have.
type Mark struct {
	archive.Stream
	Seq uint64 `json:"seq"`
}

// Commit is the commit record of a partition.
type Commit struct {
	Version   int              `json:"version"`
	Partition int              `json:"partition"`
	Analyzer  archive.Instance `json:"analyzer"`
	Epoch     uint64           `json:"epoch"`
	// Snapshot is the key of the committed snapshot; "" before the first
	// commit.
	Snapshot string `json:"snapshot,omitempty"`
	// Committed is when the snapshot was committed.
	Committed time.Time `json:"committed,omitzero"`
	// Claimed is when the holder of Epoch claimed the partition.
	Claimed time.Time `json:"claimed"`
	Marks   []Mark    `json:"marks"`
	// Resets counts the claims: each one starts the duplicate window
	// of the partition empty.
	Resets uint64 `json:"duplicate_window_resets"`
}

// Snapshot is the state of the detector set of a partition.
type Snapshot struct {
	Version     int               `json:"version"`
	Partition   int               `json:"partition"`
	Epoch       uint64            `json:"epoch"`
	Time        time.Time         `json:"time"`
	Marks       []Mark            `json:"marks"`
	Checks      checks.State      `json:"checks"`
	PII         pii.State         `json:"pii"`
	Duplicates  duplicates.State  `json:"duplicates"`
	ClockSkew   clockskew.State   `json:"clock_skew"`
	Cardinality cardinality.State `json:"cardinality"`
	// Usage tells how full each detector of the set is.
	Usage Usage `json:"usage"`
}

// Usage tells how full each detector of a set is.
type Usage struct {
	Checks      findings.Usage `json:"checks"`
	PII         findings.Usage `json:"pii"`
	Duplicates  findings.Usage `json:"duplicates"`
	ClockSkew   findings.Usage `json:"clock_skew"`
	Cardinality findings.Usage `json:"cardinality"`
}

// UsageOf tells how full each detector of d is.
func UsageOf(d *pipeline.Detectors) Usage {
	return Usage{
		Checks: d.Checks.Usage(), PII: d.PII.Usage(), Duplicates: d.Dups.Usage(), ClockSkew: d.Clock.Usage(),
		Cardinality: d.Cardinality.Usage(),
	}
}

// Stats are the counters of a store.
type Stats struct {
	// Lost counts the claims whose committed snapshot was gone or bad:
	// the partition started with empty findings.
	Lost atomic.Uint64
	// Orphans counts the removed snapshots that no commit pointed to.
	Orphans atomic.Uint64
}

// Store keeps the findings of the partitions that an analyzer holds.
type Store struct {
	st     objstore.Store
	prefix string
	p      *pipeline.Pipeline
	share  int
	mu     sync.Mutex
	parts  map[int]*part
	Stats  Stats
}

type part struct {
	det    *pipeline.Detectors
	epoch  uint64
	etag   string // of the commit record; "" when there is none
	commit Commit
	// unsure are the snapshots of the commits that failed: the storage can
	// have such a commit, thus only a later commit removes them.
	unsure []string
}

// New returns a store that adds a detector set to p for each claimed
// partition. Each set keeps 1/partitions of the rows of each detector.
func New(st objstore.Store, tenant string, p *pipeline.Pipeline, partitions int) (*Store, error) {
	if err := objstore.CheckPart("tenant", tenant); err != nil {
		return nil, err
	}
	return &Store{
		st: st, prefix: "findings/v1/" + tenant + "/", p: p, share: max(partitions, 1), parts: map[int]*part{},
	}, nil
}

// Prefix is the key prefix of the partitions of tenant.
func Prefix(tenant string) string { return "findings/v1/" + tenant + "/" }

// PartDir is the key part of partition p.
func PartDir(p int) string { return fmt.Sprintf("p%03d/", p) }

func (s *Store) commitKey(p int) string { return s.prefix + PartDir(p) + "commit.json" }

func (s *Store) snapDir(p int) string { return s.prefix + PartDir(p) + "snap/" }

// Detectors returns the set of a claimed partition, or nil (also for a
// nil store).
func (s *Store) Detectors(p int) *pipeline.Detectors {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if pt := s.parts[p]; pt != nil {
		return pt.det
	}
	return nil
}

// ReadCommit reads the commit record of a partition; ok is false when
// there is none.
func ReadCommit(ctx context.Context, st objstore.Store, key string) (Commit, objstore.Object, bool, error) {
	b, obj, err := st.Get(ctx, key, commitMaxBytes)
	if errors.Is(err, objstore.ErrNotFound) {
		return Commit{}, obj, false, nil
	}
	if err != nil {
		return Commit{}, obj, false, err
	}
	var c Commit
	if err := json.Unmarshal(b, &c); err != nil {
		return Commit{}, obj, false, fmt.Errorf("findings commit %s: %w", key, err)
	}
	return c, obj, true, nil
}

// ReadSnapshot reads and decodes a snapshot.
func ReadSnapshot(ctx context.Context, st objstore.Store, key string) (*Snapshot, error) {
	b, _, err := st.Get(ctx, key, SnapshotMaxBytes)
	if err != nil {
		return nil, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("%w %s: %w", errBad, key, err)
	}
	var snap Snapshot
	if err := json.NewDecoder(io.LimitReader(zr, 4*SnapshotMaxBytes)).Decode(&snap); err != nil {
		return nil, fmt.Errorf("%w %s: %w", errBad, key, err)
	}
	return &snap, nil
}

// Claim loads the committed findings of the partition of l into a new
// detector set and writes the commit record with the epoch of l: an
// older holder cannot commit after it.
func (s *Store) Claim(ctx context.Context, l *archive.Lease) (map[archive.Stream]uint64, error) {
	c, obj, found, err := ReadCommit(ctx, s.st, s.commitKey(l.Partition))
	if err != nil {
		return nil, err
	}
	if c.Epoch > l.Epoch {
		return nil, fmt.Errorf("%w: the findings have epoch %d", archive.ErrLeaseLost, c.Epoch)
	}
	det := pipeline.NewDetectors(s.share)
	if err := s.restore(ctx, det, c); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	c.Version, c.Partition, c.Analyzer, c.Epoch, c.Claimed = Version, l.Partition, l.Analyzer, l.Epoch, now
	c.Resets++
	etag, err := s.write(ctx, l.Partition, c, found, obj.ETag)
	if err != nil {
		return nil, err
	}
	s.cleanup(ctx, l.Partition, c.Snapshot, now)
	s.p.AddDetectors(det)
	s.mu.Lock()
	if old := s.parts[l.Partition]; old != nil {
		s.p.RemoveDetectors(old.det)
	}
	s.parts[l.Partition] = &part{det: det, epoch: l.Epoch, etag: etag, commit: c}
	s.mu.Unlock()
	return marksOf(c.Marks), nil
}

// restore loads the snapshot of c into det. A snapshot that is gone or
// bad starts the findings empty; the marks stay, so the events that it
// had are not counted again.
func (s *Store) restore(ctx context.Context, det *pipeline.Detectors, c Commit) error {
	if c.Snapshot == "" {
		return nil
	}
	snap, err := ReadSnapshot(ctx, s.st, c.Snapshot)
	if err != nil && !errors.Is(err, objstore.ErrNotFound) && !errors.Is(err, errBad) {
		return err
	}
	if err != nil {
		s.Stats.Lost.Add(1)
		slog.WarnContext(ctx, "findings: the committed snapshot is lost; the partition starts empty",
			"partition", c.Partition, "snapshot", c.Snapshot, "err", err)
		return nil
	}
	det.Checks.Restore(snap.Checks)
	det.PII.Restore(snap.PII)
	det.Dups.Restore(snap.Duplicates)
	det.Clock.Restore(snap.ClockSkew)
	det.Cardinality.Restore(snap.Cardinality)
	return nil
}

// write writes the commit record: Create when there is none, else
// Replace of the version that the holder knows. A conflict means that
// another holder wrote it: the lease is lost.
func (s *Store) write(ctx context.Context, p int, c Commit, found bool, etag string) (string, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	var obj objstore.Object
	if found {
		obj, err = s.st.Replace(ctx, s.commitKey(p), b, etag)
	} else {
		obj, err = s.st.Create(ctx, s.commitKey(p), b)
	}
	if errors.Is(err, objstore.ErrConflict) || errors.Is(err, objstore.ErrExists) {
		return "", fmt.Errorf("%w: another analyzer wrote the findings of partition %d", archive.ErrLeaseLost, p)
	}
	if err != nil {
		return "", err
	}
	if obj.ETag == "" {
		if obj, err = s.st.Head(ctx, s.commitKey(p)); err != nil {
			return "", err
		}
	}
	return obj.ETag, nil
}

// Commit writes a snapshot of the set of the partition of l with the
// watermarks pos, then points the commit record to it.
func (s *Store) Commit(ctx context.Context, l *archive.Lease, pos map[archive.Stream]uint64) error {
	s.mu.Lock()
	pt := s.parts[l.Partition]
	s.mu.Unlock()
	if pt == nil || pt.epoch != l.Epoch {
		return fmt.Errorf("%w: partition %d is not claimed with epoch %d", archive.ErrLeaseLost, l.Partition, l.Epoch)
	}
	now := time.Now().UTC()
	marks := marksList(pos)
	snap := Snapshot{
		Version: Version, Partition: l.Partition, Epoch: l.Epoch, Time: now, Marks: marks,
		Checks: pt.det.Checks.State(), PII: pt.det.PII.State(), Duplicates: pt.det.Dups.State(),
		ClockSkew: pt.det.Clock.State(), Cardinality: pt.det.Cardinality.State(), Usage: UsageOf(pt.det),
	}
	data, err := encode(snap)
	if err != nil {
		return err
	}
	key := fmt.Sprintf("%s%020d-%020d.json.gz", s.snapDir(l.Partition), l.Epoch, now.UnixNano())
	if _, err := s.st.Create(ctx, key, data); err != nil {
		return err
	}
	c := pt.commit
	c.Snapshot, c.Committed, c.Marks = key, now, marks
	etag, err := s.write(ctx, l.Partition, c, true, pt.etag)
	if errors.Is(err, archive.ErrLeaseLost) {
		etag, err = s.writeAgain(ctx, l, c)
	}
	if err != nil {
		pt.unsure = append(pt.unsure, key)
		return err
	}
	for _, old := range append(pt.unsure, pt.commit.Snapshot) {
		if old == "" {
			continue
		}
		if err := s.st.Delete(ctx, old); err != nil {
			slog.WarnContext(ctx, "findings: remove the old snapshot", "key", old, "err", err)
		}
	}
	pt.commit, pt.etag, pt.unsure = c, etag, nil
	return nil
}

// writeAgain handles a conflict of the commit c. The stored record can be
// from this holder: the storage did a write whose answer was lost. It is
// then c itself, or an earlier commit that c replaces. Else another
// analyzer has the partition.
func (s *Store) writeAgain(ctx context.Context, l *archive.Lease, c Commit) (string, error) {
	cur, obj, found, err := ReadCommit(ctx, s.st, s.commitKey(l.Partition))
	if err != nil {
		return "", err
	}
	if !found || cur.Epoch != l.Epoch || cur.Analyzer != l.Analyzer {
		return "", fmt.Errorf("%w: another analyzer wrote the findings of partition %d", archive.ErrLeaseLost, l.Partition)
	}
	if cur.Snapshot != c.Snapshot {
		return s.write(ctx, l.Partition, c, true, obj.ETag)
	}
	return obj.ETag, nil
}

// Drop removes the set of a partition from the pipeline.
func (s *Store) Drop(p int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if pt := s.parts[p]; pt != nil {
		s.p.RemoveDetectors(pt.det)
		delete(s.parts, p)
	}
}

// cleanup removes the snapshots of a partition that the commit does not
// point to and that are older than orphanAge: a newer one can be a
// commit of the old holder that is still in flight.
func (s *Store) cleanup(ctx context.Context, p int, keep string, now time.Time) {
	objs, err := s.st.List(ctx, s.snapDir(p), "", 1000)
	if err != nil {
		slog.WarnContext(ctx, "findings: list the snapshots", "partition", p, "err", err)
		return
	}
	for _, o := range objs {
		if o.Key == keep || now.Sub(o.Modified) < orphanAge {
			continue
		}
		if err := s.st.Delete(ctx, o.Key); err == nil {
			s.Stats.Orphans.Add(1)
		}
	}
}

func encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed) // the level is valid
	if err := json.NewEncoder(zw).Encode(v); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func marksOf(ms []Mark) map[archive.Stream]uint64 {
	out := make(map[archive.Stream]uint64, len(ms))
	for _, m := range ms {
		out[m.Stream] = m.Seq
	}
	return out
}

func marksList(pos map[archive.Stream]uint64) []Mark {
	out := make([]Mark, 0, len(pos))
	for s, seq := range pos {
		out = append(out, Mark{Stream: s, Seq: seq})
	}
	slices.SortFunc(out, func(a, b Mark) int { return strings.Compare(a.String(), b.String()) })
	return out
}

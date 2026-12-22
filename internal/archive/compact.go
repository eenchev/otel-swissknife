package archive

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/objstore"
)

// CompactState is the commit point of the compaction of one stream:
// the compacted segments up to Last are valid, and the original
// segments up to Last are replaced. A compacted segment after Last is
// the rest of an interrupted run: it is not valid, and the next run
// removes it.
type CompactState struct {
	Version   int `json:"version"`
	Partition int `json:"partition"`
	Stream
	Last     uint64    `json:"last_seq"`
	Analyzer Instance  `json:"analyzer"`
	Epoch    uint64    `json:"epoch"`
	Updated  time.Time `json:"updated"`
	etag     string
}

func (a *Archive) stateKey(p int, s Stream) string {
	return a.key("cmpstate", part(p), s.String()+".json")
}

func (a *Archive) cmpPrefix(p int, s Stream) string { return a.key("cmp", part(p), s.String()) + "/" }

func (a *Archive) cmpManKey(p int, s Stream, first, last uint64) string {
	return a.cmpPrefix(p, s) + seqName(first) + "-" + seqName(last) + ".json"
}

func (a *Archive) cmpSegKey(p int, s Stream, first, last uint64) string {
	return a.cmpPrefix(p, s) + seqName(first) + "-" + seqName(last) + ".seg"
}

func (a *Archive) compactState(ctx context.Context, p int, s Stream) (CompactState, error) {
	var st CompactState
	etag, err := a.getJSONTag(ctx, a.stateKey(p, s), &st)
	if errors.Is(err, objstore.ErrNotFound) {
		return CompactState{Version: Version, Partition: p, Stream: s}, nil
	}
	st.etag = etag
	return st, err
}

// compacted returns at most limit valid compacted manifests of a stream
// (Last at or before upTo), in order.
func (a *Archive) compacted(ctx context.Context, p int, s Stream, upTo uint64, limit int) ([]Manifest, error) {
	objs, err := a.st.List(ctx, a.cmpPrefix(p, s), "", limit*2)
	if err != nil {
		return nil, err
	}
	jsons := objs[:0]
	for _, o := range objs {
		if strings.HasSuffix(o.Key, ".json") && len(jsons) < limit {
			jsons = append(jsons, o)
		}
	}
	ms, err := a.manifests(ctx, jsons)
	if err != nil {
		return nil, err
	}
	out := ms[:0]
	for _, m := range ms {
		if m.Last <= upTo {
			out = append(out, m)
		}
	}
	return out, nil
}

// History returns the valid segments of a stream with events after seq
// after, for a replay: the compacted segments, then the original ones,
// at most limit. Each event is in exactly one of them.
func (a *Archive) History(ctx context.Context, p int, s Stream, after uint64, limit int) ([]Manifest, error) {
	st, err := a.compactState(ctx, p, s)
	if err != nil {
		return nil, err
	}
	var out []Manifest
	if after < st.Last {
		cs, err := a.compacted(ctx, p, s, st.Last, limit)
		if err != nil {
			return nil, err
		}
		for _, m := range cs {
			if m.Last > after {
				out = append(out, m)
			}
		}
	}
	if len(out) >= limit {
		return out[:limit], nil
	}
	rest, err := a.Committed(ctx, p, s, max(after, st.Last), limit-len(out))
	return append(out, rest...), err
}

// CompactLimits bound one compacted segment.
type CompactLimits struct {
	MaxBytes    int64
	MaxSegments int
}

// Compact merges the oldest processed segments of stream s (at or
// before its checkpoint) into one compacted segment, within lim, and
// removes the originals. It returns how many segments it merged (0: not
// enough to merge). It needs the lease of the partition. Steps, each
// safe to interrupt:
//
//  0. Claim the state: write the epoch of l into it (compare and swap),
//     thus the commit of an older holder fails.
//  1. Remove the compacted segments after the commit point (the rest of
//     an interrupted run), and the originals at or before it.
//  2. Write the compacted segment and its manifest.
//  3. Move the commit point (compare and swap): now the compacted
//     segment is valid, and the originals are not.
//  4. Remove the originals.
func (a *Archive) Compact(ctx context.Context, l *Lease, s Stream, lim CompactLimits, now time.Time) (int, error) {
	p := l.Partition
	if err := a.held(ctx, l, now); err != nil {
		return 0, err
	}
	st, err := a.compactState(ctx, p, s)
	if err != nil {
		return 0, err
	}
	if st, err = a.claimState(ctx, l, st, now); err != nil {
		return 0, err
	}
	if err := a.cleanCompaction(ctx, p, s, st.Last); err != nil {
		return 0, err
	}
	cp, err := a.Checkpoint(ctx, p, s)
	if err != nil {
		return 0, err
	}
	ms, err := a.Committed(ctx, p, s, st.Last, max(lim.MaxSegments, 2))
	if err != nil {
		return 0, err
	}
	ms, data, err := a.merge(ctx, ms, cp.Seq, lim)
	if err != nil || len(ms) < 2 {
		return 0, err
	}
	m := mergedManifest(ms, data)
	m.Segment = a.cmpSegKey(p, s, m.First, m.Last)
	if err := a.writeCompacted(ctx, m, data); err != nil {
		return 0, err
	}
	if err := a.held(ctx, l, time.Now()); err != nil {
		return 0, err
	}
	st.Last, st.Analyzer, st.Epoch, st.Updated = m.Last, l.Analyzer, l.Epoch, now.UTC()
	if err := a.saveState(ctx, st); err != nil {
		return 0, err
	}
	for _, o := range ms {
		if err := a.deleteSegment(ctx, o); err != nil {
			return len(ms), err // the next run removes the rest
		}
	}
	return len(ms), nil
}

// claimState writes the epoch of l into the compaction state before l
// changes anything: the state write of an older holder then fails, also
// when it checked its lease a moment before. Without the claim, a new
// holder could remove the compacted segment of an older holder as the
// rest of an interrupted run, and the older holder could then commit it
// and remove the originals: the range would be lost.
func (a *Archive) claimState(ctx context.Context, l *Lease, st CompactState, now time.Time) (CompactState, error) {
	switch {
	case st.Epoch > l.Epoch:
		return st, fmt.Errorf("%w: the compaction state has epoch %d", ErrLeaseLost, st.Epoch)
	case st.Epoch == l.Epoch && st.Analyzer == l.Analyzer:
		return st, nil
	}
	st.Analyzer, st.Epoch, st.Updated = l.Analyzer, l.Epoch, now.UTC()
	data, err := jsonBytes(st)
	if err != nil {
		return st, err
	}
	var o objstore.Object
	if st.etag == "" {
		o, err = a.st.Create(ctx, a.stateKey(st.Partition, st.Stream), data)
	} else {
		o, err = a.st.Replace(ctx, a.stateKey(st.Partition, st.Stream), data, st.etag)
	}
	if errors.Is(err, objstore.ErrExists) || errors.Is(err, objstore.ErrConflict) {
		// An older holder committed a run just now: the next run reads it.
		return st, fmt.Errorf("archive: claim the compaction of %s: %w", st.Stream, err)
	}
	if err != nil {
		return st, err
	}
	st.etag = o.ETag
	return st, nil
}

// cleanCompaction is step 1 of Compact.
func (a *Archive) cleanCompaction(ctx context.Context, p int, s Stream, last uint64) error {
	start := ""
	if last > 0 {
		start = a.cmpPrefix(p, s) + seqName(last+1)
	}
	for {
		objs, err := a.st.List(ctx, a.cmpPrefix(p, s), start, listPage)
		if err != nil {
			return err
		}
		for _, o := range objs {
			var first uint64
			if _, err := fmt.Sscanf(o.Key[len(a.cmpPrefix(p, s)):], "%16x", &first); err == nil && first > last {
				if err := a.st.Delete(ctx, o.Key); err != nil {
					return err
				}
			}
		}
		if len(objs) < listPage {
			break
		}
	}
	for {
		ms, err := a.Committed(ctx, p, s, 0, listPage)
		if err != nil {
			return err
		}
		n := 0
		for _, m := range ms {
			if m.Last > last {
				return nil
			}
			if err := a.deleteSegment(ctx, m); err != nil {
				return err
			}
			n++
		}
		if n < listPage {
			return nil
		}
	}
}

// merge reads the processed segments of ms in order, within lim, and
// returns the ones that it took and the merged segment data.
func (a *Archive) merge(
	ctx context.Context, ms []Manifest, cpSeq uint64, lim CompactLimits,
) ([]Manifest, []byte, error) {
	var took []Manifest
	var recs [][]byte
	var size int64
	for _, m := range ms {
		if m.Last > cpSeq || (len(took) > 0 && size+m.Bytes > lim.MaxBytes) {
			break
		}
		data, _, err := a.st.Get(ctx, m.Segment, m.Bytes)
		if err != nil {
			return nil, nil, err
		}
		if sha(data) != m.SHA256 {
			return nil, nil, fmt.Errorf("%w: %s does not match its manifest", ErrCorrupt, m.Segment)
		}
		r, err := decodeSegment(data)
		if err != nil {
			return nil, nil, err
		}
		took, recs, size = append(took, m), append(recs, r...), size+m.Bytes
	}
	return took, encodeSegment(recs), nil
}

func mergedManifest(ms []Manifest, data []byte) Manifest {
	first, last := ms[0], ms[len(ms)-1]
	m := Manifest{
		Version: Version, Tenant: first.Tenant, Partition: first.Partition, Stream: first.Stream,
		First: first.First, Last: last.Last, Bytes: int64(len(data)), SHA256: sha(data),
		Signals: map[string]int{}, FirstReceived: first.FirstReceived, LastReceived: last.LastReceived,
		Created: last.Created, Compacted: true,
	}
	for _, o := range ms {
		m.Events += o.Events
		for k, v := range maps.All(o.Signals) {
			m.Signals[k] += v
		}
		if o.FirstReceived.Before(m.FirstReceived) {
			m.FirstReceived = o.FirstReceived
		}
		if o.LastReceived.After(m.LastReceived) {
			m.LastReceived = o.LastReceived
		}
	}
	return m
}

// writeCompacted is step 2 of Compact. The data of the same range is
// the same in each run, thus a repeated write finds equal objects.
func (a *Archive) writeCompacted(ctx context.Context, m Manifest, data []byte) error {
	if _, err := a.st.Create(ctx, m.Segment, data); err != nil && !errors.Is(err, objstore.ErrExists) {
		return err
	}
	if o, err := a.st.Head(ctx, m.Segment); err != nil || o.Size != m.Bytes {
		_ = a.st.Delete(ctx, m.Segment)
		return fmt.Errorf("archive: compacted segment %s: %d bytes (%w), want %d", m.Segment, o.Size, err, m.Bytes)
	}
	return a.createManifest(ctx, a.cmpManKey(m.Partition, m.Stream, m.First, m.Last), m)
}

func (a *Archive) saveState(ctx context.Context, st CompactState) error {
	data, err := jsonBytes(st)
	if err != nil {
		return err
	}
	if st.etag == "" {
		_, err = a.st.Create(ctx, a.stateKey(st.Partition, st.Stream), data)
	} else {
		_, err = a.st.Replace(ctx, a.stateKey(st.Partition, st.Stream), data, st.etag)
	}
	if !errors.Is(err, objstore.ErrExists) && !errors.Is(err, objstore.ErrConflict) {
		return err
	}
	cur, err := a.compactState(ctx, st.Partition, st.Stream)
	if err != nil {
		return err
	}
	if cur.Last == st.Last && cur.Epoch == st.Epoch && cur.Analyzer == st.Analyzer {
		return nil // this run wrote it, only the answer was lost
	}
	return fmt.Errorf("%w: another analyzer compacted the stream", ErrLeaseLost)
}

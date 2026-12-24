package archive

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/par"
)

// listPage is the page size of the listings.
const listPage = 1000

// Backlog is the work of one stream that waits for the analyzers.
type Backlog struct {
	Stream
	Checkpoint uint64 `json:"checkpoint_seq"`
	Segments   int    `json:"pending_segments"`
	Events     int    `json:"pending_events"`
	Bytes      int64  `json:"pending_bytes"`
	// Oldest is when the oldest pending event arrived.
	Oldest time.Time `json:"oldest_pending,omitzero"`
	// More is true when the stream has more pending segments than the
	// limit that the call read.
	More bool `json:"more,omitempty"`
}

// Backlog reads the pending segments of stream s in partition p, at
// most limit of them, from the checkpoint.
func (a *Archive) Backlog(ctx context.Context, p int, s Stream, limit int) (Backlog, error) {
	cp, err := a.Checkpoint(ctx, p, s)
	if err != nil {
		return Backlog{}, err
	}
	ms, err := a.Next(ctx, p, s, cp.Seq, limit+1)
	if err != nil {
		return Backlog{}, err
	}
	b := Backlog{Stream: s, Checkpoint: cp.Seq}
	if len(ms) > limit {
		ms, b.More = ms[:limit], true
	}
	for _, m := range ms {
		b.Segments++
		b.Events += telemetry(m.Signals)
		b.Bytes += m.Bytes
		if b.Oldest.IsZero() || m.FirstReceived.Before(b.Oldest) {
			b.Oldest = m.FirstReceived
		}
	}
	return b, nil
}

// Backlogs is Backlog for all streams of partition p.
func (a *Archive) Backlogs(ctx context.Context, p, limit int) ([]Backlog, error) {
	ss, err := a.Streams(ctx, p)
	if err != nil {
		return nil, err
	}
	bs, errs := make([]Backlog, len(ss)), make([]error, len(ss))
	par.Each(len(ss), ioParallel, func(i int) { bs[i], errs[i] = a.Backlog(ctx, p, ss[i], limit) })
	return bs, errors.Join(errs...)
}

// RetentionResult tells what Expire did.
type RetentionResult struct {
	Deleted int `json:"deleted_segments"`
	// Kept counts the expired segments that Expire kept because the
	// analyzers did not process them yet.
	Kept    int `json:"kept_unprocessed"`
	Orphans int `json:"deleted_orphans"`
}

// Expire removes the segments of partition p that are processed (at or
// before the checkpoint) and older than maxAge. It never removes a
// segment after the checkpoint, also when it is old. It also removes
// segments without a manifest (failed writes) older than maxAge. It needs
// the lease of the partition. Segments are in time order in a stream,
// thus Expire reads each stream only up to the first segment that it
// keeps.
func (a *Archive) Expire(ctx context.Context, l *Lease, maxAge time.Duration, now time.Time) (RetentionResult, error) {
	var res RetentionResult
	if err := a.held(ctx, l, now); err != nil {
		return res, err
	}
	streams, err := a.Streams(ctx, l.Partition)
	if err != nil {
		return res, err
	}
	cut := now.Add(-maxAge)
	for _, s := range streams {
		if err := a.expireStream(ctx, l.Partition, s, cut, &res); err != nil {
			return res, err
		}
	}
	if err := a.expireOrphans(ctx, l.Partition, cut, &res); err != nil {
		return res, err
	}
	return res, a.expireCheckpoints(ctx, l.Partition, cut)
}

// expireCheckpoints removes the checkpoint and the compaction state of a
// stream that has no segments any more, when the checkpoint is older
// than cut: the ingestor boot ended long ago. The stream of a Kafka log has
// no end: without its checkpoint, the analyzers would process again all that
// Kafka still has.
func (a *Archive) expireCheckpoints(ctx context.Context, p int, cut time.Time) error {
	objs, err := objstore.ListAll(ctx, a.st, a.key("cp", part(p))+"/")
	if err != nil {
		return err
	}
	for _, o := range objs {
		name := strings.TrimSuffix(o.Key[strings.LastIndex(o.Key, "/")+1:], ".json")
		s, ok := parseStream(name)
		if !ok || s.Ingestor == KafkaStream || !o.Modified.Before(cut) {
			continue
		}
		left := 0
		for _, prefix := range []string{
			a.key("man", part(p), name) + "/", a.key("seg", part(p), name) + "/",
			a.cmpPrefix(p, s),
		} {
			objs, err := a.st.List(ctx, prefix, "", 1)
			if err != nil {
				return err
			}
			left += len(objs)
		}
		if left > 0 {
			continue
		}
		if err := a.st.Delete(ctx, a.stateKey(p, s)); err != nil {
			return err
		}
		if err := a.st.Delete(ctx, o.Key); err != nil {
			return err
		}
	}
	return nil
}

func (a *Archive) expireStream(ctx context.Context, p int, s Stream, cut time.Time, res *RetentionResult) error {
	cp, err := a.Checkpoint(ctx, p, s)
	if err != nil {
		return err
	}
	state, err := a.compactState(ctx, p, s)
	if err != nil {
		return err
	}
	// The compacted segments first: they are the oldest. The first page is
	// one segment: most runs find that it is not old, and must not read the
	// manifests of all segments.
	for page := 1; ; page = listPage {
		ms, err := a.compacted(ctx, p, s, state.Last, page)
		if err != nil {
			return err
		}
		n, err := a.expireList(ctx, ms, cp.Seq, cut, res)
		if err != nil {
			return err
		}
		if n < len(ms) {
			return nil // a kept compacted segment: the originals are newer
		}
		if len(ms) < page {
			break
		}
	}
	for page := 1; ; page = listPage {
		ms, err := a.Committed(ctx, p, s, 0, page)
		if err != nil || len(ms) == 0 {
			return err
		}
		n, err := a.expireList(ctx, ms, cp.Seq, cut, res)
		if err != nil || n < len(ms) {
			return err
		}
	}
}

// expireList removes the manifests of ms in order while they are
// processed and older than cut; it returns how many it removed.
func (a *Archive) expireList(
	ctx context.Context, ms []Manifest, cpSeq uint64, cut time.Time, res *RetentionResult,
) (int, error) {
	n := 0
	for n < len(ms) && ms[n].Created.Before(cut) {
		if ms[n].Last > cpSeq {
			res.Kept++
			break
		}
		n++
	}
	for _, m := range ms[:n] {
		if m.Offloaded > 0 {
			if err := a.expirePayloads(ctx, m); err != nil {
				return 0, err
			}
		}
	}
	if err := a.deleteSegments(ctx, ms[:n]); err != nil {
		return 0, err
	}
	res.Deleted += n
	return n, nil
}

// expirePayloads removes the payloads of the events of a segment, before the
// segment: only the segment knows them.
func (a *Archive) expirePayloads(ctx context.Context, m Manifest) error {
	evs, err := a.Read(ctx, m)
	if errors.Is(err, objstore.ErrNotFound) || errors.Is(err, ErrCorrupt) {
		return nil // an interrupted run removed them, or nobody can know them
	}
	if err != nil {
		return err
	}
	errs := make([]error, len(evs))
	par.Each(len(evs), ioParallel, func(i int) { errs[i] = a.dropPayloads(ctx, evs[i]) })
	return errors.Join(errs...)
}

// deleteSegments removes the segments of ms, many at the same time.
func (a *Archive) deleteSegments(ctx context.Context, ms []Manifest) error {
	errs := make([]error, len(ms))
	par.Each(len(ms), ioParallel, func(i int) { errs[i] = a.deleteSegment(ctx, ms[i]) })
	return errors.Join(errs...)
}

// deleteSegment removes the data first, then the manifest: an
// interrupted delete leaves a manifest without data, which the next run
// removes, never data that looks committed and is half gone.
func (a *Archive) deleteSegment(ctx context.Context, m Manifest) error {
	if err := a.st.Delete(ctx, m.Segment); err != nil {
		return err
	}
	key := a.manKey(m.Partition, m.Stream, m.Last)
	if m.Compacted {
		key = cmpManKey(m)
	}
	return a.st.Delete(ctx, key)
}

// expireOrphans removes segment data without a manifest, older than cut:
// a write that failed before its commit. The client of such a segment
// got an error.
func (a *Archive) expireOrphans(ctx context.Context, p int, cut time.Time, res *RetentionResult) error {
	names, err := a.st.Dirs(ctx, a.key("seg", part(p))+"/")
	if err != nil {
		return err
	}
	for _, n := range names {
		s, ok := parseStream(n)
		if !ok {
			continue
		}
		objs, err := a.st.List(ctx, a.key("seg", part(p), n)+"/", "", listPage)
		if err != nil {
			return err
		}
		for _, o := range objs {
			if !o.Modified.Before(cut) {
				break
			}
			var seq uint64
			name := strings.TrimSuffix(o.Key[strings.LastIndex(o.Key, "/")+1:], ".seg")
			if _, err := fmt.Sscanf(name, "%x", &seq); err != nil {
				continue
			}
			_, err := a.st.Head(ctx, a.manKey(p, s, seq))
			if err == nil {
				break // committed: expireStream decides
			}
			if !errors.Is(err, objstore.ErrNotFound) {
				return err
			}
			if err := a.st.Delete(ctx, o.Key); err != nil {
				return err
			}
			res.Orphans++
		}
	}
	return nil
}

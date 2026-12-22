// Package analyzer processes the ingress archive in the analyzer role
// (docs/analyzer.md). An analyzer takes the leases of free partitions,
// reads the committed segments after each checkpoint, gives each event to
// its handler, makes the results durable and then moves the checkpoint.
// It also compacts the processed segments and removes the expired ones.
//
// The delivery is at least once: after a crash, the events after the last
// checkpoint are processed again. A window of recent event ids drops the
// duplicates that one process sees.
package analyzer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/objstore"
)

// Handler processes the events and keeps the results.
type Handler interface {
	// Handle processes one event. w.Done gets Done() when the results of
	// the event are complete in memory. An error means that the event is
	// bad and cannot be processed: the analyzer counts and skips it.
	Handle(ev *ingest.Event, w Work) error
	// Sync makes the results of all handled events durable. The
	// analyzer moves the checkpoints only after Sync returns nil.
	Sync() error
}

// Work tells the handler how to process one event.
type Work struct {
	// Partition is the partition of the event.
	Partition int
	// Detect is false for an event that the committed findings of the
	// partition have already: the detectors skip it, the captures do not
	// (docs/analyzer.md#durable-findings).
	Detect bool
	// Captured is true for an event that this process captured before it
	// lost the lease and took it again: only the detectors need it, their
	// new set starts from the committed findings.
	Captured bool
	// Done gets Done() when the results of the event are complete.
	Done *sync.WaitGroup
}

// Results keeps the findings of each held partition durable
// (docs/analyzer.md#durable-findings).
type Results interface {
	// Claim loads the committed findings of a partition for a new lease
	// and fences the older holders. It returns the watermark of each
	// stream: the last seq that the committed findings have. lost tells
	// that the committed findings could not be read: the partition starts
	// with empty findings.
	Claim(ctx context.Context, l *archive.Lease) (marks map[archive.Stream]uint64, lost bool, err error)
	// Commit makes the findings of the partition durable, with the
	// positions of its streams. It runs after Handler.Sync and before the
	// checkpoint moves.
	Commit(ctx context.Context, l *archive.Lease, pos map[archive.Stream]uint64) error
	// Drop forgets the findings of a partition that the analyzer gave up.
	Drop(p int)
}

// Config sets the work of an analyzer.
type Config struct {
	// LeaseTTL is how long a lease stays valid without a renewal. Keep it
	// much longer than the storage latency and the clock skew.
	LeaseTTL time.Duration
	// Poll is the time between two steps.
	Poll time.Duration
	// Batch is the most segments of one stream in one step.
	Batch int
	// Parallel is the most segment reads at the same time.
	Parallel int
	// MaxPartitions caps the leases of the analyzer (0: no cap).
	MaxPartitions int
	// Peers counts the live analyzers, this one included (nil: the
	// analyzer takes all partitions up to MaxPartitions). The analyzer
	// asks at most once per LeaseTTL and holds its fair share: the
	// partitions divided by the live analyzers, rounded up. It takes more
	// when analyzers are gone and gives leases back when analyzers join.
	Peers func(context.Context) (int, error)
	// Settle is how long a new count of live analyzers must stay before
	// the share changes, so that an analyzer that flaps up and down moves
	// no leases (0: at once).
	Settle time.Duration
	// Dedup is the size of the window of recent event ids.
	Dedup int
	// CompactEvery is the time between two compaction and retention runs
	// (0: never).
	CompactEvery time.Duration
	// Compact bounds one compacted segment.
	Compact archive.CompactLimits
	// MaxAge removes the processed segments that are older (0: keep).
	MaxAge time.Duration
	// CommitEvery is the time between two saves of the results, each
	// followed by the checkpoint moves. A short time saves big captures
	// often; a long time processes more events again after a crash.
	CommitEvery time.Duration
	// StepTimeout limits the storage calls of one step.
	StepTimeout time.Duration
	// Results keeps the findings durable (nil: in memory only).
	Results Results
}

func (c *Config) defaults() {
	orDefault(&c.LeaseTTL, 30*time.Second)
	orDefault(&c.Poll, time.Second)
	orDefault(&c.Batch, 16)
	orDefault(&c.Parallel, 4)
	orDefault(&c.Dedup, 100000)
	orDefault(&c.CommitEvery, 5*time.Second)
	orDefault(&c.StepTimeout, c.LeaseTTL/2)
	orDefault(&c.Compact.MaxBytes, 64<<20)
	orDefault(&c.Compact.MaxSegments, 100)
}

func orDefault[T comparable](v *T, d T) {
	var zero T
	if *v == zero {
		*v = d
	}
}

// Stats are the counters of an analyzer.
type Stats struct {
	Events     atomic.Uint64 // events handled
	Duplicates atomic.Uint64 // events dropped by the dedup window
	Failed     atomic.Uint64 // bad events, skipped
	Segments   atomic.Uint64 // segments processed
	Errors     atomic.Uint64 // failed steps (retried)
	LeasesLost atomic.Uint64
	Compacted  atomic.Uint64 // segments merged
	Expired    atomic.Uint64 // segments removed by the retention
	Leases     atomic.Int64  // leases held now
	// Lag is the age in seconds of the oldest event of the last step, or 0.
	Lag atomic.Int64
	// Commits counts the findings commits of the partitions.
	Commits atomic.Uint64
	// Claims counts the partitions whose committed findings the analyzer
	// loaded. Each claim starts the duplicate window of the partition
	// empty.
	Claims atomic.Uint64
	// Lost counts the losses of findings: a claim whose committed snapshot
	// was gone or bad, and a stream whose checkpoint is after its mark (the
	// commit record was gone), so the findings miss the events between them.
	Lost atomic.Uint64
	// Replayed counts the segments that the committed findings had: only
	// the captures processed them again.
	Replayed atomic.Uint64
}

// Analyzer processes the partitions that it holds.
type Analyzer struct {
	ar   *archive.Archive
	id   archive.Instance
	cfg  Config
	h    Handler
	seen *window
	held map[int]*archive.Lease
	// pos is the last handled seq of each stream; pending is the
	// checkpoint moves that wait for the next commit.
	pos     map[streamKey]uint64
	pending map[streamKey]*advance
	// marks are the watermarks of the committed findings of each claimed
	// partition: a partition without them waits for its claim.
	marks map[int]map[archive.Stream]uint64
	// gen counts the claims; gens is the claim of each held partition.
	gen    uint64
	gens   map[int]uint64
	maint  time.Time
	commit time.Time
	// peers is the settled count of live analyzers (0: not known yet),
	// read at peersAt.
	peers   Settled
	peersAt time.Time
	// leases is a copy of the held leases for other goroutines.
	leases atomic.Pointer[[]archive.Lease]
	badEvs badRing
	Stats  Stats
}

type streamKey struct {
	p int
	s archive.Stream
}

// New makes an analyzer for the boot id of the analyzer instance.
func New(ar *archive.Archive, id archive.Instance, h Handler, cfg Config) *Analyzer {
	cfg.defaults()
	return &Analyzer{
		ar: ar, id: id, cfg: cfg, h: h, seen: newWindow(cfg.Dedup), held: map[int]*archive.Lease{},
		pos: map[streamKey]uint64{}, pending: map[streamKey]*advance{}, commit: time.Now(),
		marks: map[int]map[archive.Stream]uint64{}, gens: map[int]uint64{},
	}
}

// Run does a step at each poll until ctx ends, then gives up the leases.
func (a *Analyzer) Run(ctx context.Context) {
	t := time.NewTicker(a.cfg.Poll)
	defer t.Stop()
	for {
		a.Step(ctx, time.Now())
		select {
		case <-ctx.Done():
			stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), a.cfg.StepTimeout)
			a.flush(stop)
			cancel()
			a.release(context.WithoutCancel(ctx))
			return
		case <-t.C:
		}
	}
}

// Step takes and renews leases, processes the new segments of the held
// partitions, and compacts and expires them when it is time.
func (a *Analyzer) Step(parent context.Context, now time.Time) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(parent, a.cfg.StepTimeout)
	defer cancel()
	a.lease(ctx, now)
	var lag time.Duration
	for _, l := range a.held {
		if !a.claim(ctx, l) {
			continue
		}
		oldest, err := a.partition(ctx, l)
		a.fail("process", l, err)
		if !oldest.IsZero() {
			lag = max(lag, now.Sub(oldest))
		}
	}
	a.Stats.Lag.Store(int64(lag.Seconds()))
	a.commitStep(parent, now, now.Add(time.Since(start)))
	a.Stats.Leases.Store(int64(len(a.held)))
	a.publish()
}

// commitStep is the second part of a step that began at now: the commit,
// the leases to give back and the maintenance. It has its own time limit:
// a slow storage or a long backlog can use all the time of the first part,
// and must not stop the checkpoints. It renews the leases first when they
// are due at later, the time now.
func (a *Analyzer) commitStep(parent context.Context, now, later time.Time) {
	ctx, cancel := context.WithTimeout(parent, a.cfg.StepTimeout)
	defer cancel()
	a.renew(ctx, later)
	if now.Sub(a.commit) >= a.cfg.CommitEvery {
		a.flush(ctx)
	}
	a.shed(ctx, now)
	if a.cfg.CompactEvery > 0 && now.Sub(a.maint) >= a.cfg.CompactEvery {
		a.maint = now
		a.maintain(ctx)
	}
}

// share is how many leases the analyzer may hold: its fair share of the
// partitions for the settled count of live analyzers, at most
// MaxPartitions. Without a count, it is all partitions up to
// MaxPartitions.
func (a *Analyzer) share(ctx context.Context, now time.Time) int {
	parts := a.ar.Partitions()
	limit := parts
	if a.cfg.MaxPartitions > 0 {
		limit = min(parts, a.cfg.MaxPartitions)
	}
	if a.cfg.Peers == nil {
		return limit
	}
	if a.peersAt.IsZero() || now.Sub(a.peersAt) >= a.cfg.LeaseTTL {
		a.peersAt = now
		n, err := a.cfg.Peers(ctx)
		if err != nil {
			a.Stats.Errors.Add(1)
			slog.WarnContext(ctx, "analyzer: count the live analyzers", "err", err)
		} else if old := a.peers.Value(); a.peers.Observe(max(n, 1), now, a.cfg.Settle) != old && old != 0 {
			slog.InfoContext(ctx, "analyzer: live analyzers changed", "from", old, "to", a.peers.Value())
		}
	}
	n := a.peers.Value()
	if n <= 0 {
		return limit
	}
	return min(limit, (parts+n-1)/n)
}

// shed gives up the leases over the share, the highest partitions first,
// once their results are saved and their checkpoints moved: another
// analyzer came back and takes them.
func (a *Analyzer) shed(ctx context.Context, now time.Time) {
	limit := a.share(ctx, now)
	if len(a.held) <= limit {
		return
	}
	ps := slices.Sorted(maps.Keys(a.held))
	for _, p := range slices.Backward(ps) {
		if len(a.held) <= limit {
			return
		}
		if a.waiting(p) {
			continue // the next commit moves its checkpoints first
		}
		if err := a.ar.Release(ctx, a.held[p], now); err != nil {
			a.fail("release", a.held[p], err)
			continue
		}
		slog.InfoContext(ctx, "analyzer: lease given back", "partition", p)
		a.drop(p)
	}
}

// waiting reports whether partition p has checkpoint moves that wait for
// a commit.
func (a *Analyzer) waiting(p int) bool {
	for k := range a.pending {
		if k.p == p {
			return true
		}
	}
	return false
}

// publish copies the held leases for Leases.
func (a *Analyzer) publish() {
	ls := make([]archive.Lease, 0, len(a.held))
	for _, l := range a.held {
		ls = append(ls, *l)
	}
	slices.SortFunc(ls, func(x, y archive.Lease) int { return x.Partition - y.Partition })
	a.leases.Store(&ls)
}

// Leases returns the leases that the analyzer held after its last step.
// It is safe to call from any goroutine.
func (a *Analyzer) Leases() []archive.Lease {
	if p := a.leases.Load(); p != nil {
		return *p
	}
	return nil
}

// renew renews the held leases after a third of their TTL.
func (a *Analyzer) renew(ctx context.Context, now time.Time) {
	for _, l := range a.held {
		if now.Sub(l.Renewed) >= a.cfg.LeaseTTL/3 {
			a.fail("renew", l, a.ar.Renew(ctx, l, a.cfg.LeaseTTL, now))
		}
	}
}

// lease renews the held leases and takes free partitions up to the share.
func (a *Analyzer) lease(ctx context.Context, now time.Time) {
	a.renew(ctx, now)
	limit := a.share(ctx, now)
	for p := range a.ar.Partitions() {
		if len(a.held) >= limit {
			return
		}
		if a.held[p] != nil {
			continue
		}
		l, err := a.ar.Acquire(ctx, p, a.id, a.cfg.LeaseTTL, now)
		if errors.Is(err, archive.ErrLeased) {
			continue
		}
		if err != nil {
			a.Stats.Errors.Add(1)
			slog.WarnContext(ctx, "analyzer: lease", "partition", p, "err", err)
			return // the storage fails: try again at the next step
		}
		slog.InfoContext(ctx, "analyzer: lease taken", "partition", p, "epoch", l.Epoch)
		a.held[p] = l
	}
}

// fail counts and logs err. A lost lease is dropped with the progress
// on its partition: the new holder starts from the checkpoints.
func (a *Analyzer) fail(what string, l *archive.Lease, err error) {
	if err == nil {
		return
	}
	if errors.Is(err, archive.ErrLeaseLost) {
		a.Stats.LeasesLost.Add(1)
		a.drop(l.Partition)
		slog.Warn("analyzer: lease lost", "partition", l.Partition, "err", err)
		return
	}
	a.Stats.Errors.Add(1)
	slog.Warn("analyzer: "+what, "partition", l.Partition, "err", err)
}

// claim loads the committed findings of a partition once per lease;
// false while it fails.
func (a *Analyzer) claim(ctx context.Context, l *archive.Lease) bool {
	if _, ok := a.marks[l.Partition]; ok {
		return true
	}
	if a.cfg.Results == nil {
		a.marks[l.Partition] = nil
		return true
	}
	wm, lost, err := a.cfg.Results.Claim(ctx, l)
	if err != nil {
		a.fail("claim findings", l, err)
		return false
	}
	a.Stats.Claims.Add(1)
	if lost {
		a.Stats.Lost.Add(1)
	}
	a.gen++
	a.gens[l.Partition] = a.gen
	a.marks[l.Partition] = wm
	return true
}

// drop forgets a partition: its lease, its progress, its pending
// checkpoint moves and its findings.
func (a *Analyzer) drop(p int) {
	delete(a.held, p)
	if _, ok := a.marks[p]; ok && a.cfg.Results != nil {
		a.cfg.Results.Drop(p)
	}
	delete(a.marks, p)
	delete(a.gens, p)
	for k := range a.pos {
		if k.p == p {
			delete(a.pos, k)
			delete(a.pending, k)
		}
	}
}

// advance is a checkpoint move that waits for the Sync of the results.
type advance struct {
	l      *archive.Lease
	seq    uint64
	events uint64
}

// partition processes the new segments of each stream of a partition. It
// returns when the oldest new event arrived. A stream that fails (for
// example a segment that cannot be read) does not stop the other streams.
func (a *Analyzer) partition(ctx context.Context, l *archive.Lease) (time.Time, error) {
	streams, err := a.ar.Streams(ctx, l.Partition)
	if err != nil {
		return time.Time{}, err
	}
	var oldest time.Time
	var errs []error
	for _, s := range streams {
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}
		first, err := a.stream(ctx, l, s)
		if err != nil {
			errs = append(errs, fmt.Errorf("stream %s: %w", s, err))
			continue
		}
		if !first.IsZero() && (oldest.IsZero() || first.Before(oldest)) {
			oldest = first
		}
	}
	return oldest, errors.Join(errs...)
}

// after is where the work on a stream goes on: the last handled seq, or
// the checkpoint.
func (a *Analyzer) after(ctx context.Context, k streamKey) (uint64, error) {
	if seq, ok := a.pos[k]; ok {
		return seq, nil
	}
	cp, err := a.ar.Checkpoint(ctx, k.p, k.s)
	if err != nil {
		return 0, err
	}
	if mark := a.marks[k.p][k.s]; a.cfg.Results != nil && cp.Seq > mark {
		// The checkpoint moves only after the findings commit: the commit
		// record of the partition was lost.
		a.Stats.Lost.Add(1)
		slog.WarnContext(ctx, "analyzer: the findings miss processed segments", "partition", k.p,
			"stream", k.s.String(), "mark", mark, "checkpoint", cp.Seq)
	}
	a.pos[k] = cp.Seq
	return cp.Seq, nil
}

// stream handles the next segments of s, at most Batch.
func (a *Analyzer) stream(ctx context.Context, l *archive.Lease, s archive.Stream) (time.Time, error) {
	k := streamKey{l.Partition, s}
	after, err := a.after(ctx, k)
	if err != nil {
		return time.Time{}, err
	}
	ms, err := a.ar.Committed(ctx, l.Partition, s, after, a.cfg.Batch)
	if err != nil || len(ms) == 0 {
		return time.Time{}, err
	}
	segs, err := a.read(ctx, ms)
	if err != nil {
		return time.Time{}, err
	}
	// All payloads are read before the first event is handled: a storage
	// error leaves no segment half processed.
	unread, err := a.resolve(l.Partition, segs)
	if err != nil {
		return time.Time{}, err
	}
	var wg sync.WaitGroup
	var n uint64
	mark := a.marks[l.Partition][s]
	for i, evs := range segs {
		w := Work{Partition: l.Partition, Detect: ms[i].Last > mark, Done: &wg}
		if !w.Detect {
			a.Stats.Replayed.Add(1)
		}
		for _, ev := range evs {
			if a.event(ev, unread[ev], w) {
				n++
			}
		}
	}
	wg.Wait()
	a.Stats.Segments.Add(uint64(len(ms)))
	last := ms[len(ms)-1].Last
	a.pos[k] = last
	ad := a.pending[k]
	if ad == nil {
		ad = &advance{l: l}
		a.pending[k] = ad
	}
	ad.seq, ad.events = last, ad.events+n
	return ms[0].FirstReceived, nil
}

// resolve reads the payloads of the events that the window does not have.
// It returns the events whose payload is gone or bad; the error is a
// storage error (retry).
func (a *Analyzer) resolve(p int, segs [][]*ingest.Event) (map[*ingest.Event]error, error) {
	bad := map[*ingest.Event]error{}
	for _, evs := range segs {
		for _, ev := range evs {
			if at, ok := a.seen.get(ev.ID); ok && !a.again(p, at) {
				continue
			}
			err := a.ar.Resolve(ev)
			if errors.Is(err, objstore.ErrNotFound) || errors.Is(err, ingest.ErrPayload) {
				bad[ev] = err
			} else if err != nil {
				return nil, err
			}
		}
	}
	return bad, nil
}

// again reports whether the detectors need an event of partition p that
// the window has: it was handled under an earlier claim of p, whose
// detector set is gone.
func (a *Analyzer) again(p int, at handled) bool { return at.p == p && at.gen != a.gens[p] }

// event handles one event, unless the window has it; false for a
// duplicate and for a bad event (unread is why its payload is gone),
// which is counted and skipped.
func (a *Analyzer) event(ev *ingest.Event, unread error, w Work) bool {
	if at, ok := a.seen.get(ev.ID); ok {
		if !w.Detect || !a.again(w.Partition, at) {
			a.Stats.Duplicates.Add(1)
			return false
		}
		w.Captured = true
	}
	a.seen.put(ev.ID, handled{w.Partition, a.gens[w.Partition]})
	if unread != nil {
		a.bad(ev, unread)
		return false
	}
	if err := a.h.Handle(ev, w); err != nil {
		a.bad(ev, err)
		return false
	}
	a.Stats.Events.Add(1)
	return true
}

func (a *Analyzer) bad(ev *ingest.Event, err error) {
	a.Stats.Failed.Add(1)
	a.badEvs.add(ev, err, time.Now())
	slog.Warn("analyzer: event skipped", "event_id", ev.ID, "ingestor_id", ev.Ingestor, "err", err)
}

// read reads the segments, at most Parallel at the same time, and keeps
// their order.
func (a *Analyzer) read(ctx context.Context, ms []archive.Manifest) ([][]*ingest.Event, error) {
	out := make([][]*ingest.Event, len(ms))
	errs := make([]error, len(ms))
	sem := make(chan struct{}, a.cfg.Parallel)
	var wg sync.WaitGroup
	for i, m := range ms {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i], errs[i] = a.ar.Read(ctx, m)
		})
	}
	wg.Wait()
	return out, errors.Join(errs...)
}

// flush makes the results durable, then moves the checkpoints. A move
// that fails stays pending for the next flush.
func (a *Analyzer) flush(ctx context.Context) {
	a.commit = time.Now()
	if len(a.pending) == 0 {
		return
	}
	if err := a.h.Sync(); err != nil {
		a.Stats.Errors.Add(1)
		slog.WarnContext(ctx, "analyzer: save results; the checkpoints stay", "err", err)
		return
	}
	committed := a.commitResults(ctx)
	for k, ad := range a.pending {
		if a.held[k.p] != ad.l {
			delete(a.pending, k) // the lease is lost
			continue
		}
		if !committed[k.p] {
			continue // the next flush tries again
		}
		err := a.ar.Advance(ctx, ad.l, k.s, ad.seq, ad.events, time.Now())
		if err == nil {
			delete(a.pending, k)
		}
		a.fail("checkpoint", ad.l, err)
	}
}

// commitResults commits the findings of each partition with pending
// checkpoint moves. It returns the partitions whose moves can go on.
func (a *Analyzer) commitResults(ctx context.Context) map[int]bool {
	ok := map[int]bool{}
	for k := range a.pending {
		ok[k.p] = a.held[k.p] != nil
	}
	if a.cfg.Results == nil {
		return ok
	}
	for p := range ok {
		l := a.held[p]
		if l == nil {
			continue
		}
		pos := map[archive.Stream]uint64{}
		for k, seq := range a.pos {
			if k.p == p {
				pos[k.s] = seq
			}
		}
		// The marks of the streams without new events stay.
		marks := mergeMarks(a.marks[p], pos)
		err := a.cfg.Results.Commit(ctx, l, marks)
		ok[p] = err == nil
		if err == nil {
			a.marks[p] = marks
			a.Stats.Commits.Add(1)
		}
		a.fail("commit findings", l, err)
	}
	return ok
}

// mergeMarks is a copy of marks with the positions of pos. A mark never
// moves back: during a replay the position is behind the mark, and the
// findings have the events up to the mark already.
func mergeMarks(marks, pos map[archive.Stream]uint64) map[archive.Stream]uint64 {
	out := maps.Clone(marks)
	if out == nil {
		out = map[archive.Stream]uint64{}
	}
	for s, seq := range pos {
		out[s] = max(out[s], seq)
	}
	return out
}

// maintain compacts the processed segments of each held stream and
// removes the expired ones.
func (a *Analyzer) maintain(ctx context.Context) {
	for _, l := range a.held {
		a.fail("compact", l, a.compact(ctx, l))
		if a.cfg.MaxAge <= 0 || a.held[l.Partition] == nil {
			continue
		}
		res, err := a.ar.Expire(ctx, l, a.cfg.MaxAge, time.Now())
		a.Stats.Expired.Add(uint64(max(res.Deleted+res.Orphans, 0)))
		a.fail("retention", l, err)
	}
}

func (a *Analyzer) compact(ctx context.Context, l *archive.Lease) error {
	streams, err := a.ar.Streams(ctx, l.Partition)
	if err != nil {
		return err
	}
	for _, s := range streams {
		n, err := a.ar.Compact(ctx, l, s, a.cfg.Compact, time.Now())
		a.Stats.Compacted.Add(uint64(max(n, 0)))
		if err != nil {
			return err
		}
	}
	return nil
}

// release gives up all leases, so another analyzer can take them now.
func (a *Analyzer) release(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	for p, l := range a.held {
		if err := a.ar.Release(ctx, l, time.Now()); err != nil {
			slog.WarnContext(ctx, "analyzer: release lease", "partition", p, "err", err)
		}
		a.drop(p)
	}
	a.Stats.Leases.Store(0)
	a.publish()
}

// handled is where an event was handled: its partition and the claim.
type handled struct {
	p   int
	gen uint64
}

// window remembers the last n event ids.
type window struct {
	n    int
	ids  map[string]handled
	ring []string
	next int
}

func newWindow(n int) *window {
	return &window{n: max(n, 1), ids: make(map[string]handled, min(n, 1<<16))}
}

func (w *window) get(id string) (handled, bool) {
	at, ok := w.ids[id]
	return at, ok
}

// put records id, or a new place for an id that the window has.
func (w *window) put(id string, at handled) {
	if _, ok := w.ids[id]; !ok {
		if len(w.ring) < w.n {
			w.ring = append(w.ring, id)
		} else {
			delete(w.ids, w.ring[w.next])
			w.ring[w.next] = id
			w.next = (w.next + 1) % w.n
		}
	}
	w.ids[id] = at
}

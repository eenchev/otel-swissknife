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
	"math/rand/v2"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/kafkalog"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/par"
)

// Handler processes the events and keeps the results.
type Handler interface {
	// Handle processes one event: its results are complete in memory when
	// Handle returns. Calls run at the same time. An error means that the
	// event is bad and cannot be processed: the analyzer counts and skips
	// it.
	Handle(ev *ingest.Event, w Work) error
	// Deliver gets the answers of the destinations to earlier events of
	// the partition: their results are complete in memory. seen tells
	// whether this process handled an event lately.
	Deliver(ds []flow.Delivery, seen func(eventID string) bool)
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
	// checkpoint moves. The commits of the partitions run at the same time.
	Commit(ctx context.Context, l *archive.Lease, pos map[archive.Stream]uint64) error
	// Share exchanges with the other analyzers what the findings need from
	// them. It returns the partitions whose findings changed: they need a
	// commit, also without new events. The analyzer calls it before each
	// round of commits; last is true for the last one before a stop.
	Share(ctx context.Context, last bool) (changed []int, err error)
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
	// Rare is the time between two looks for something that seldom changes:
	// new streams, free leases, and new segments of streams that were quiet
	// for coldAfter (0: at each step). These looks cost most of the storage
	// calls of an idle analyzer.
	Rare time.Duration
	// Batch is the most segments of one stream in one step.
	Batch int
	// Parallel is the most segment reads, and the most streams, at the
	// same time.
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
	// NoCompact leaves out the compaction: only the retention runs.
	NoCompact bool
	// Compact bounds one compacted segment.
	Compact archive.CompactLimits
	// CompactParallel is how many partitions the compaction and the
	// retention work on at the same time. Each can hold two times the
	// largest compacted segment in memory.
	CompactParallel int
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
	// Log is the Kafka log of the ingestors (nil: they write segments). The
	// analyzer also processes the segments that the storage still has.
	Log *kafkalog.Reader
	// ArchiveEvery is the longest time before the events of the Kafka log go
	// to the archive. Compact.MaxBytes is the largest segment.
	ArchiveEvery time.Duration
	// LogTopic gives the stream and the ranges of the log.
	LogTopic *kafkalog.Log
}

func (c *Config) defaults() {
	orDefault(&c.LeaseTTL, 30*time.Second)
	orDefault(&c.Poll, time.Second)
	orDefault(&c.Batch, 16)
	orDefault(&c.Parallel, 8)
	orDefault(&c.Dedup, 100000)
	orDefault(&c.CommitEvery, 5*time.Second)
	orDefault(&c.StepTimeout, c.LeaseTTL/2)
	orDefault(&c.Compact.MaxBytes, 64<<20)
	orDefault(&c.Compact.MaxSegments, 100)
	orDefault(&c.CompactParallel, 2)
	orDefault(&c.ArchiveEvery, time.Minute)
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
	// Archived counts the segments that the analyzer wrote from the Kafka log.
	Archived atomic.Uint64
	// Missed counts the records that Kafka removed before an analyzer
	// processed them.
	Missed atomic.Uint64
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
	commit time.Time
	// changed are the partitions whose findings changed without a new event
	// since their last commit.
	changed map[int]bool
	// streams are the known streams of each claimed partition.
	streams map[int]*partStreams
	// active is when each stream last had a new segment.
	active map[streamKey]time.Time
	// looked is the last look for free leases that found not enough of
	// them for the share lookedFor.
	looked    time.Time
	lookedFor int
	// scan is the next partition of the look for free ones.
	scan int
	// compacted is the position of each stream at the end of its last
	// complete compaction, and expired the last retention run. Only the
	// maintenance uses them.
	compacted map[streamKey]compactedAt
	expired   time.Time
	// maint is the start of the last maintenance run; upkeep is the run
	// itself, beside the steps.
	maint  time.Time
	upkeep sync.WaitGroup
	busy   atomic.Bool
	// full is set when a stream has more segments than one step reads.
	full bool
	// peers is the settled count of live analyzers (0: not known yet),
	// read at peersAt.
	peers   Settled
	peersAt time.Time
	// leases is a copy of the held leases for other goroutines.
	leases atomic.Pointer[[]archive.Lease]
	badEvs badRing
	// logs are the partitions of the Kafka log that the analyzer reads.
	logs map[int]*logPart
	// logRetry is when a partition that failed can start again.
	logRetry map[int]time.Time
	// polled is the last look for segments, with a Kafka log.
	polled time.Time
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
		pos: map[streamKey]uint64{}, pending: map[streamKey]*advance{}, changed: map[int]bool{}, commit: time.Now(),
		marks: map[int]map[archive.Stream]uint64{}, gens: map[int]uint64{},
		logs: map[int]*logPart{}, logRetry: map[int]time.Time{}, streams: map[int]*partStreams{},
		active: map[streamKey]time.Time{}, compacted: map[streamKey]compactedAt{},
	}
}

// Run does a step at each poll until ctx ends, then gives up the leases.
// While a stream has more segments than one step reads (a backlog, for
// example after an outage), the next step starts at once.
func (a *Analyzer) Run(ctx context.Context) {
	t := time.NewTicker(a.cfg.Poll)
	defer t.Stop()
	for {
		a.Step(ctx, time.Now())
		if (a.full || a.cfg.Log != nil) && ctx.Err() == nil {
			continue // with a Kafka log, the step itself waits for records
		}
		select {
		case <-ctx.Done():
			a.upkeep.Wait()
			stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), a.cfg.StepTimeout)
			a.flush(stop, true)
			cancel()
			a.release(context.WithoutCancel(ctx))
			if a.cfg.Log != nil {
				a.cfg.Log.Close()
			}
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
	oldest := a.process(ctx)
	if a.cfg.Log != nil {
		oldest = earlier(oldest, a.processLog(ctx))
	}
	if !oldest.IsZero() {
		lag = max(now.Sub(oldest), 0)
	}
	a.Stats.Lag.Store(int64(lag.Seconds()))
	a.commitStep(parent, now, now.Add(time.Since(start)))
	a.Stats.Leases.Store(int64(len(a.held)))
	a.publish()
}

// commitStep is the second part of a step that began at now: the commit,
// the leases to give back and the maintenance. Its parts have their own time
// limits: a slow storage or a long backlog can use all the time of the first
// part, and must not stop the checkpoints. It renews the leases first when they
// are due at later, the time now.
func (a *Analyzer) commitStep(parent context.Context, now, later time.Time) {
	rctx, stop := context.WithTimeout(parent, a.cfg.StepTimeout)
	a.renew(rctx, later)
	stop()
	if now.Sub(a.commit) >= a.cfg.CommitEvery {
		a.flush(parent, false)
	}
	ctx, cancel := context.WithTimeout(parent, a.cfg.StepTimeout)
	defer cancel()
	a.shed(ctx, now)
	if a.cfg.CompactEvery > 0 && now.Sub(a.maint) >= a.cfg.CompactEvery && a.busy.CompareAndSwap(false, true) {
		a.maint = now
		a.publish()
		todo := a.compactable()
		a.upkeep.Go(func() {
			defer a.busy.Store(false)
			a.maintain(parent, todo)
		})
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
	var due []*archive.Lease
	for _, l := range a.held {
		if now.Sub(l.Renewed) >= a.cfg.LeaseTTL/3 {
			due = append(due, l)
		}
	}
	if len(due) == 0 {
		return
	}
	errs := make([]error, len(due))
	par.Each(len(due), a.cfg.Parallel, func(i int) { errs[i] = a.ar.Renew(ctx, due[i], a.cfg.LeaseTTL, now) })
	for i, l := range due {
		a.fail("renew", l, errs[i])
	}
	a.publish() // the maintenance uses the published leases
}

// lease renews the held leases and takes free partitions up to the share.
func (a *Analyzer) lease(ctx context.Context, now time.Time) {
	a.renew(ctx, now)
	limit := a.share(ctx, now)
	if limit <= a.lookedFor && now.Sub(a.looked) < a.cfg.Rare {
		return
	}
	a.lookedFor = 0
	// The rest of the step is for the segments. On a slow storage, one look
	// at all partitions can take longer than a step: the next step goes on
	// where this one stopped.
	ctx, cancel := context.WithTimeout(ctx, a.cfg.StepTimeout/3)
	defer cancel()
	for len(a.held) < limit {
		ps := a.candidates(min(a.cfg.Parallel, limit-len(a.held)))
		if len(ps) == 0 {
			a.scan, a.looked, a.lookedFor = 0, now, limit
			return
		}
		if !a.acquire(ctx, ps, now) {
			return // the storage fails or is slow: go on at the next step
		}
	}
	a.scan = 0
}

// candidates are the next partitions, at most n, that the analyzer does not
// hold and did not look at in this scan.
func (a *Analyzer) candidates(n int) []int {
	var ps []int
	for p := a.scan; p < a.ar.Partitions() && len(ps) < n; p++ {
		if a.held[p] == nil {
			ps = append(ps, p)
		}
	}
	return ps
}

// acquire takes the free partitions of ps, and moves the scan behind them.
// After an error, the scan stops at the partition that failed.
func (a *Analyzer) acquire(ctx context.Context, ps []int, now time.Time) bool {
	ls, errs := make([]*archive.Lease, len(ps)), make([]error, len(ps))
	par.Each(len(ps), a.cfg.Parallel, func(i int) {
		ls[i], errs[i] = a.ar.Acquire(ctx, ps[i], a.id, a.cfg.LeaseTTL, now)
	})
	ok := true
	for i, p := range ps {
		switch err := errs[i]; {
		case err == nil:
			slog.InfoContext(ctx, "analyzer: lease taken", "partition", p, "epoch", ls[i].Epoch)
			a.held[p] = ls[i]
		case !errors.Is(err, archive.ErrLeased):
			a.Stats.Errors.Add(1)
			slog.WarnContext(ctx, "analyzer: lease", "partition", p, "err", err)
			ok = false
		}
		if ok {
			a.scan = p + 1
		}
	}
	return ok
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
	a.dropLog(p)
	if _, ok := a.marks[p]; ok && a.cfg.Results != nil {
		a.cfg.Results.Drop(p)
	}
	delete(a.marks, p)
	delete(a.gens, p)
	delete(a.changed, p)
	delete(a.streams, p)
	for k := range a.pos {
		if k.p == p {
			delete(a.pos, k)
			delete(a.active, k)
			delete(a.pending, k)
		}
	}
}

// advance is a checkpoint move that waits for the Sync of the results.
type advance struct {
	l      *archive.Lease
	seq    uint64
	events atomic.Uint64
	// received is when the ingestor wrote the event at seq (Kafka log only).
	received time.Time
}

// crew runs the handler for many events at the same time, at most one for
// each CPU: only these events are decoded in memory.
type crew struct {
	wg   sync.WaitGroup
	free chan struct{}
}

func newCrew() *crew { return &crew{free: make(chan struct{}, runtime.GOMAXPROCS(0))} }

// run calls fn in the background; it waits for a free place first.
func (c *crew) run(fn func()) {
	c.free <- struct{}{}
	c.wg.Go(func() {
		defer func() { <-c.free }()
		fn()
	})
}

// batch is the next segments of one stream. A fetch fills it; the step
// handles it.
type batch struct {
	k     streamKey
	after uint64 // the segments start after this seq
	// first is set when after comes from the checkpoint: the analyzer did
	// not handle the stream before under this lease.
	first bool
	ms    []archive.Manifest
	segs  [][]*ingest.Event
	full  bool // the stream can have more segments now
	late  bool // the time of the step ended before the fetch started
	err   error
}

// process handles the new segments of the streams of all claimed
// partitions. It returns when the oldest new event arrived. The storage
// calls of the streams overlap (at most Parallel streams), thus the latency
// of the storage does not add up. The handler works on many events at the
// same time; process returns when it ended with all of them. A stream that fails (for example a segment that cannot
// be read) does not stop the other streams.
func (a *Analyzer) process(ctx context.Context) time.Time {
	a.full = false
	if now := time.Now(); a.cfg.Log != nil {
		if now.Sub(a.polled) < a.cfg.Poll {
			return time.Time{}
		}
		a.polled = now
	}
	errs := map[int][]error{}
	batches := make(chan *batch)
	todo := a.batches(ctx, errs)
	reads := make(chan struct{}, a.cfg.Parallel)
	go func() {
		defer close(batches)
		par.Each(len(todo), a.cfg.Parallel, func(i int) {
			a.fetch(ctx, todo[i], reads)
			batches <- todo[i]
		})
	}()
	var oldest time.Time
	work := newCrew()
	for b := range batches {
		if b.late {
			a.full = true
			continue
		}
		err := b.err
		if err == nil {
			err = a.handle(ctx, b, work)
		}
		if err != nil {
			errs[b.k.p] = append(errs[b.k.p], fmt.Errorf("stream %s: %w", b.k.s, err))
			continue
		}
		if len(b.ms) > 0 && (oldest.IsZero() || b.ms[0].FirstReceived.Before(oldest)) {
			oldest = b.ms[0].FirstReceived
		}
	}
	work.wg.Wait()
	for p, es := range errs {
		if l := a.held[p]; l != nil {
			a.fail("process", l, errors.Join(es...))
		}
	}
	return oldest
}

// partStreams are the known streams of a claimed partition.
type partStreams struct {
	ss []archive.Stream
	// next is when the analyzer lists the streams again.
	next time.Time
}

// coldAfter is how long a stream has no new segment before the analyzer
// looks at it only when it lists the streams (Config.Rare). Most of these
// streams are of ingestor boots that ended.
const coldAfter = 5 * time.Minute

func (a *Analyzer) cold(k streamKey, now time.Time) bool { return now.Sub(a.active[k]) > coldAfter }

// list lists the streams of those partitions of ps whose time has come. A new
// stream is a new start of an ingestor, which writes to more partitions:
// the next step then lists all of them.
func (a *Analyzer) list(ctx context.Context, ps []int, now time.Time, errs map[int][]error) (listed map[int]bool) {
	var due []int
	for _, p := range ps {
		if s := a.streams[p]; s == nil || !now.Before(s.next) {
			due = append(due, p)
		}
	}
	found, ferrs := make([][]archive.Stream, len(due)), make([]error, len(due))
	par.Each(len(due), a.cfg.Parallel, func(i int) { found[i], ferrs[i] = a.ar.Written(ctx, due[i]) })
	listed = map[int]bool{}
	fresh := false
	for i, p := range due {
		if ferrs[i] != nil {
			errs[p] = append(errs[p], ferrs[i])
			continue
		}
		listed[p] = true
		ss := found[i]
		if old := a.streams[p]; old != nil {
			fresh = fresh || slices.ContainsFunc(ss, func(s archive.Stream) bool { return !slices.Contains(old.ss, s) })
			// The compaction can have taken all segments of an active stream.
			for _, s := range old.ss {
				if !slices.Contains(ss, s) && !a.cold(streamKey{p, s}, now) {
					ss = append(ss, s)
				}
			}
		}
		// Not all partitions at the same time: a new ingestor then shows
		// sooner.
		wait := a.cfg.Rare/2 + time.Duration(rand.Int64N(int64(a.cfg.Rare/2)+1)) //nolint:gosec // no secret
		a.streams[p] = &partStreams{ss: ss, next: now.Add(wait)}
	}
	if fresh {
		for p, s := range a.streams {
			if !listed[p] {
				s.next = now
			}
		}
	}
	return listed
}

// batches claims the held partitions and returns an empty batch for each of
// their streams that can have new segments, in random order: when the time of a step is over before
// its last stream, it is not the same stream each time.
func (a *Analyzer) batches(ctx context.Context, errs map[int][]error) []*batch {
	var ps []int
	for p, l := range a.held {
		if a.claim(ctx, l) {
			ps = append(ps, p)
		}
	}
	now := time.Now()
	listed := a.list(ctx, ps, now, errs)
	var out []*batch
	for _, p := range ps {
		if a.streams[p] == nil {
			continue // the first listing failed
		}
		for _, s := range a.streams[p].ss {
			k := streamKey{p, s}
			seq, ok := a.pos[k]
			if ok && !listed[p] && a.cold(k, now) {
				continue
			}
			out = append(out, &batch{k: k, after: seq, first: !ok})
		}
	}
	rand.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}

// batchBytes limits the segments that one step reads of one stream, after
// the first one: with Parallel, it bounds the memory of the reads.
const batchBytes = 32 << 20

// fetch reads the next segments of the stream of b, at most Batch. It runs
// beside the step and uses only b and the archive.
func (a *Analyzer) fetch(ctx context.Context, b *batch, reads chan struct{}) {
	if b.late = ctx.Err() != nil; b.late {
		return
	}
	if b.first {
		var cp archive.Checkpoint
		if cp, b.err = a.ar.Checkpoint(ctx, b.k.p, b.k.s); b.err != nil {
			return
		}
		b.after = cp.Seq
	}
	if b.ms, b.err = a.ar.Next(ctx, b.k.p, b.k.s, b.after, a.cfg.Batch); b.err != nil {
		return
	}
	b.full = len(b.ms) == a.cfg.Batch
	var size int64
	for i, m := range b.ms {
		if size += m.RawBytes; i > 0 && size > batchBytes {
			b.ms, b.full = b.ms[:i], true
			break
		}
	}
	b.segs = make([][]*ingest.Event, len(b.ms))
	errs := make([]error, len(b.ms))
	par.Each(len(b.ms), a.cfg.Parallel, func(i int) {
		reads <- struct{}{}
		defer func() { <-reads }()
		b.segs[i], errs[i] = a.ar.Read(ctx, b.ms[i])
	})
	// The segments before the first failed read are complete: the step uses
	// them. A step that throws them away can never end a backlog on a storage
	// that is slower than its time limit allows.
	for i, err := range errs {
		if err == nil {
			continue
		}
		if i == 0 {
			b.err = errors.Join(errs...)
			return
		}
		b.ms, b.segs, b.full = b.ms[:i], b.segs[:i], true
		return
	}
}

// handle gives the events of b to the handler. It does not wait for the
// end of the work.
func (a *Analyzer) handle(ctx context.Context, b *batch, work *crew) error {
	k, l := b.k, a.held[b.k.p]
	if b.first {
		a.start(ctx, k, b.after)
	}
	if len(b.ms) == 0 {
		return nil
	}
	// All payloads are read before the first event is handled: a storage
	// error leaves no segment half processed.
	unread, err := a.resolve(k.p, b.segs)
	if err != nil {
		return err
	}
	ad := a.pending[k]
	if ad == nil {
		ad = &advance{l: l}
		a.pending[k] = ad
	}
	mark := a.marks[k.p][k.s]
	for i, evs := range b.segs {
		w := Work{Partition: k.p, Detect: b.ms[i].Last > mark}
		if !w.Detect {
			a.Stats.Replayed.Add(1)
		}
		for _, ev := range evs {
			if len(ev.Deliveries) > 0 {
				work.wg.Wait() // their events can be in work
				a.h.Deliver(ev.Deliveries, a.handled)
				continue
			}
			a.event(ev, unread[ev], w, ad, work)
		}
	}
	a.Stats.Segments.Add(uint64(len(b.ms)))
	ad.seq = b.ms[len(b.ms)-1].Last
	a.pos[k], a.active[k] = ad.seq, time.Now()
	a.full = a.full || b.full
	return nil
}

// start notes the checkpoint seq as the position of a stream that is new
// under this lease.
func (a *Analyzer) start(ctx context.Context, k streamKey, seq uint64) {
	if mark := a.marks[k.p][k.s]; a.cfg.Results != nil && seq > mark {
		// The checkpoint moves only after the findings commit: the commit
		// record of the partition was lost.
		a.Stats.Lost.Add(1)
		slog.WarnContext(ctx, "analyzer: the findings miss processed segments", "partition", k.p,
			"stream", k.s.String(), "mark", mark, "checkpoint", seq)
	}
	a.pos[k], a.active[k] = seq, time.Now()
}

// resolve reads the payloads of the events that the window does not have.
// It returns the events whose payload is gone or bad; the error is a
// storage error (retry).
func (a *Analyzer) resolve(p int, segs [][]*ingest.Event) (map[*ingest.Event]error, error) {
	var todo []*ingest.Event
	for _, evs := range segs {
		for _, ev := range evs {
			if at, ok := a.seen.get(ev.ID); ev.CanonicalRef == nil || (ok && !a.again(p, at)) {
				continue
			}
			todo = append(todo, ev)
		}
	}
	errs := make([]error, len(todo))
	par.Each(len(todo), a.cfg.Parallel, func(i int) { errs[i] = a.ar.Resolve(todo[i]) })
	bad := map[*ingest.Event]error{}
	for i, err := range errs {
		if errors.Is(err, objstore.ErrNotFound) || errors.Is(err, ingest.ErrPayload) {
			bad[todo[i]] = err
		} else if err != nil {
			return nil, err
		}
	}
	return bad, nil
}

// handled reports whether the window has the event.
func (a *Analyzer) handled(id string) bool {
	_, ok := a.seen.get(id)
	return ok
}

// again reports whether the detectors need an event of partition p that
// the window has: it was handled under an earlier claim of p, whose
// detector set is gone.
func (a *Analyzer) again(p int, at handled) bool { return at.p == p && at.gen != a.gens[p] }

// event gives one event to the handler, unless the window has it. It
// counts and skips a duplicate and a bad event (unread is why its payload
// is gone).
func (a *Analyzer) event(ev *ingest.Event, unread error, w Work, ad *advance, work *crew) {
	if at, ok := a.seen.get(ev.ID); ok {
		if !w.Detect || !a.again(w.Partition, at) {
			a.Stats.Duplicates.Add(1)
			return
		}
		w.Captured = true
	}
	a.seen.put(ev.ID, handled{w.Partition, a.gens[w.Partition]})
	if unread != nil {
		a.bad(ev, unread)
		return
	}
	work.run(func() {
		if err := a.h.Handle(ev, w); err != nil {
			a.bad(ev, err)
			return
		}
		a.Stats.Events.Add(1)
		ad.events.Add(1)
	})
}

func (a *Analyzer) bad(ev *ingest.Event, err error) {
	a.Stats.Failed.Add(1)
	a.badEvs.add(ev, err, time.Now())
	slog.Warn("analyzer: event skipped", "event_id", ev.ID, "ingestor_id", ev.Ingestor, "err", err)
}

// sync makes the results durable. A save of big captures can take longer
// than a lease: the leases stay renewed while it runs.
func (a *Analyzer) sync(parent context.Context) error {
	done := make(chan error, 1)
	go func() { done <- a.h.Sync() }()
	t := time.NewTicker(a.cfg.LeaseTTL / 3)
	defer t.Stop()
	for {
		select {
		case err := <-done:
			return err
		case now := <-t.C:
			ctx, cancel := context.WithTimeout(parent, a.cfg.LeaseTTL/3)
			a.renew(ctx, now)
			cancel()
		}
	}
}

// flush makes the results durable, then moves the checkpoints. A move
// that fails stays pending for the next flush. The commit and the moves
// have their own time limit: else a save that takes longer than the limit
// of the step would stop the checkpoints for ever.
func (a *Analyzer) flush(parent context.Context, last bool) {
	a.commit = time.Now()
	a.exchange(parent, last)
	if len(a.pending) == 0 && len(a.changed) == 0 {
		return
	}
	err := a.sync(parent)
	ctx, cancel := context.WithTimeout(parent, a.cfg.StepTimeout)
	defer cancel()
	if err != nil {
		a.Stats.Errors.Add(1)
		slog.WarnContext(ctx, "analyzer: save results; the checkpoints stay", "err", err)
		return
	}
	committed := a.commitResults(ctx)
	var ks []streamKey
	for k, ad := range a.pending {
		switch {
		case a.held[k.p] != ad.l:
			delete(a.pending, k) // the lease is lost
		case committed[k.p]: // else the next flush tries again
			ks = append(ks, k)
		}
	}
	errs := make([]error, len(ks))
	par.Each(len(ks), a.cfg.Parallel, func(i int) {
		ad := a.pending[ks[i]]
		errs[i] = a.ar.Advance(ctx, ad.l, ks[i].s, ad.seq, ad.events.Load(), ad.received, time.Now())
	})
	for i, k := range ks {
		ad := a.pending[k]
		if ad == nil {
			continue // an earlier move of the partition lost the lease
		}
		if errs[i] == nil {
			delete(a.pending, k)
		}
		a.fail("checkpoint", ad.l, errs[i])
	}
}

// exchange shares the findings with the other analyzers. A failure stops
// nothing: the next flush tries again.
func (a *Analyzer) exchange(parent context.Context, last bool) {
	if a.cfg.Results == nil {
		return
	}
	ctx, cancel := context.WithTimeout(parent, a.cfg.StepTimeout)
	defer cancel()
	changed, err := a.cfg.Results.Share(ctx, last)
	for _, p := range changed {
		if a.held[p] != nil {
			a.changed[p] = true
		}
	}
	if err != nil {
		a.Stats.Errors.Add(1)
		slog.WarnContext(ctx, "analyzer: share the recent items", "err", err)
	}
}

// commitResults commits the findings of each partition with pending
// checkpoint moves or changed findings. It returns the partitions whose moves can go on.
func (a *Analyzer) commitResults(ctx context.Context) map[int]bool {
	ok := map[int]bool{}
	for k := range a.pending {
		ok[k.p] = a.held[k.p] != nil
	}
	for p := range a.changed {
		ok[p] = true
	}
	if a.cfg.Results == nil {
		return ok
	}
	var ls []*archive.Lease
	for p := range ok {
		if l := a.held[p]; l != nil {
			ls = append(ls, l)
		}
	}
	marks, errs := make([]map[archive.Stream]uint64, len(ls)), make([]error, len(ls))
	par.Each(len(ls), a.cfg.Parallel, func(i int) {
		pos := map[archive.Stream]uint64{}
		for k, seq := range a.pos {
			if k.p == ls[i].Partition {
				pos[k.s] = seq
			}
		}
		// The marks of the streams without new events stay.
		marks[i] = mergeMarks(a.marks[ls[i].Partition], pos)
		errs[i] = a.cfg.Results.Commit(ctx, ls[i], marks[i])
	})
	for i, l := range ls {
		ok[l.Partition] = errs[i] == nil
		if errs[i] == nil {
			a.marks[l.Partition] = marks[i]
			delete(a.changed, l.Partition)
			a.Stats.Commits.Add(1)
		}
		a.fail("commit findings", l, errs[i])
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

// compactedAt is a position under a lease.
type compactedAt struct{ epoch, seq uint64 }

// compactable are the streams with checkpoints that the analyzer moved or
// read under its leases, for the maintenance. A stream whose checkpoint did
// not move since its last complete compaction has nothing to merge.
func (a *Analyzer) compactable() map[streamKey]compactedAt {
	out := map[streamKey]compactedAt{}
	for k, seq := range a.pos {
		if a.logs[k.p] != nil && k.s == a.logs[k.p].stream {
			continue // its tail writes large segments
		}
		if l := a.held[k.p]; l != nil && a.pending[k] == nil {
			out[k] = compactedAt{l.Epoch, seq}
		} else if l != nil {
			out[k] = compactedAt{} // the checkpoint moves soon: compact again
		}
	}
	return out
}

// retentionRuns is how many times the retention runs in one MaxAge: a
// segment stays at most 1% longer.
const retentionRuns = 100

// maintain compacts the processed segments of each held stream and
// removes the expired ones. It runs beside the steps: on a slow storage it
// takes longer than a step. It uses the published leases, and each durable
// step of the archive checks the lease again. A lost lease only ends its
// work on the partition: the steps find the loss on their own.
func (a *Analyzer) maintain(ctx context.Context, todo map[streamKey]compactedAt) {
	ls := a.Leases()
	expire := a.cfg.MaxAge > 0 && time.Since(a.expired) >= a.cfg.MaxAge/retentionRuns
	if expire {
		a.expired = time.Now()
	}
	maps.DeleteFunc(a.compacted, func(k streamKey, _ compactedAt) bool { _, ok := todo[k]; return !ok })
	work := map[int][]archive.Stream{}
	for k, at := range todo {
		if at.epoch == 0 || a.compacted[k] != at {
			work[k.p] = append(work[k.p], k.s)
		}
	}
	var mu sync.Mutex
	done := func(k streamKey) { mu.Lock(); a.compacted[k] = todo[k]; mu.Unlock() }
	par.Each(len(ls), a.cfg.CompactParallel, func(i int) {
		p := ls[i].Partition
		if !a.cfg.NoCompact {
			if err := a.compact(ctx, p, work[p], done); err != nil {
				a.upkeepFailed(ctx, "compact", p, err)
			}
		}
		if !expire {
			return
		}
		if err := a.expire(ctx, p); err != nil {
			a.upkeepFailed(ctx, "retention", p, err)
		}
	})
}

func (a *Analyzer) upkeepFailed(ctx context.Context, what string, p int, err error) {
	if ctx.Err() != nil {
		return // the analyzer stops
	}
	a.Stats.Errors.Add(1)
	slog.WarnContext(ctx, "analyzer: "+what, "partition", p, "err", err)
}

// leaseOf is a copy of the held lease of partition p; nil when the
// analyzer does not hold it any more.
func (a *Analyzer) leaseOf(p int) *archive.Lease {
	for _, l := range a.Leases() {
		if l.Partition == p {
			return &l
		}
	}
	return nil
}

func (a *Analyzer) expire(parent context.Context, p int) error {
	l := a.leaseOf(p)
	if l == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, a.cfg.LeaseTTL)
	defer cancel()
	res, err := a.ar.Expire(ctx, l, a.cfg.MaxAge, time.Now())
	a.Stats.Expired.Add(uint64(max(res.Deleted+res.Orphans, 0)))
	return err
}

// compact merges the processed segments of the streams of partition p, in
// as many runs as the limits of one compacted segment need. A stream that fails
// does not stop the others; done gets each other one.
func (a *Analyzer) compact(ctx context.Context, p int, streams []archive.Stream, done func(streamKey)) error {
	var errs []error
	for _, s := range streams {
		more, err := true, error(nil)
		for more && err == nil {
			more, err = a.compactOnce(ctx, p, s)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("stream %s: %w", s, err))
			continue
		}
		done(streamKey{p, s})
	}
	return errors.Join(errs...)
}

func (a *Analyzer) compactOnce(parent context.Context, p int, s archive.Stream) (more bool, err error) {
	l := a.leaseOf(p)
	if l == nil || parent.Err() != nil {
		return false, parent.Err()
	}
	ctx, cancel := context.WithTimeout(parent, a.cfg.LeaseTTL)
	defer cancel()
	n, more, err := a.ar.Compact(ctx, l, s, a.cfg.Compact, time.Now())
	a.Stats.Compacted.Add(uint64(max(n, 0)))
	return more, err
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

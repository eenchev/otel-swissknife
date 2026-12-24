package analyzer

import (
	"context"
	"log/slog"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/kafkalog"
)

// logPart is a held partition of the Kafka log (docs/kafka-log.md).
type logPart struct {
	stream archive.Stream
	// done is the checkpoint at the start: the events up to it only go to
	// the archive.
	done uint64
	// tail archives the events.
	tail *archive.Tail
}

// tailMemory limits the compressed events of all open segments together.
const tailMemory = 64 << 20

// startLogs starts the log of the claimed partitions. A partition that
// fails starts at the next step.
func (a *Analyzer) startLogs(ctx context.Context) {
	var todo []*archive.Lease
	now := time.Now()
	for p, l := range a.held {
		if a.logs[p] == nil && now.After(a.logRetry[p]) && a.claim(ctx, l) {
			todo = append(todo, l)
		}
	}
	if len(todo) == 0 {
		return
	}
	ranges, err := a.cfg.LogTopic.Ranges(ctx)
	if err != nil {
		a.Stats.Errors.Add(1)
		slog.WarnContext(ctx, "analyzer: read the ranges of the Kafka log", "err", err)
		for _, l := range todo {
			a.logRetry[l.Partition] = now.Add(a.cfg.Poll)
		}
		return
	}
	for _, l := range todo {
		if err := a.startLog(ctx, l, ranges[l.Partition]); err != nil {
			a.logRetry[l.Partition] = now.Add(a.cfg.Poll)
			a.fail("start the Kafka log", l, err)
		}
	}
}

func (a *Analyzer) startLog(ctx context.Context, l *archive.Lease, r kafkalog.Range) error {
	p, s := l.Partition, a.cfg.LogTopic.Stream()
	cp, err := a.ar.Checkpoint(ctx, p, s)
	if err != nil {
		return err
	}
	tail, err := a.ar.OpenTail(ctx, l, s, func(archive.Manifest) { a.Stats.Archived.Add(1) })
	if err != nil {
		return err
	}
	a.logs[p] = &logPart{stream: s, done: cp.Seq, tail: tail}
	k := streamKey{p, s}
	a.start(ctx, k, cp.Seq)
	from := min(cp.Seq, tail.Last())
	if r.Last < from {
		// Only an unclean election or a restore of the brokers does this.
		slog.ErrorContext(ctx, "analyzer: the Kafka log lost records that were processed already: "+
			"new events wait until the log is as long as before", "partition", p, "checkpoint", cp.Seq, "last", r.Last)
	}
	if r.Before > from {
		a.missed(ctx, k, cp.Seq, r.Before)
		from = r.Before
	}
	a.pos[k] = from
	a.cfg.Log.Start(p, from)
	return nil
}

// missed counts the records after seq up to before that Kafka removed
// before an analyzer processed them.
func (a *Analyzer) missed(ctx context.Context, k streamKey, seq, before uint64) {
	if before <= seq {
		slog.WarnContext(ctx, "analyzer: Kafka removed processed records before they were in the archive",
			"partition", k.p, "before", before)
		return
	}
	a.Stats.Missed.Add(before - seq)
	slog.ErrorContext(ctx, "analyzer: Kafka removed records that nobody processed: "+
		"make the retention of the topic longer than the longest stop of the analyzers",
		"partition", k.p, "records", before-seq)
}

func (a *Analyzer) dropLog(p int) {
	lp := a.logs[p]
	if lp == nil {
		return
	}
	a.cfg.Log.Stop(p)
	lp.tail.Close()
	delete(a.logs, p)
}

// processLog handles the next records of the Kafka log. It waits for them at
// most until the next look for segments. It returns when the oldest event
// arrived.
func (a *Analyzer) processLog(ctx context.Context) time.Time {
	a.startLogs(ctx)
	wait := time.Until(a.polled.Add(a.cfg.Poll))
	if a.full {
		wait = 0
	}
	pctx, cancel := context.WithTimeout(ctx, max(wait, time.Millisecond))
	batches := a.cfg.Log.Poll(pctx)
	cancel()
	var oldest time.Time
	work := newCrew()
	for _, b := range batches {
		lp := a.logs[b.Partition]
		if lp == nil {
			continue
		}
		got, err := a.handleLog(ctx, lp, b, work)
		oldest = earlier(oldest, got)
		if err == nil {
			err = b.Err
		}
		if err != nil {
			a.fail("process the Kafka log", a.held[b.Partition], err)
			// It starts again from its checkpoint, not at once: the next
			// step can come without a pause.
			a.dropLog(b.Partition)
			a.logRetry[b.Partition] = time.Now().Add(a.cfg.Poll)
		}
	}
	work.wg.Wait()
	a.sealTails(time.Now())
	return oldest
}

// handleLog gives the records of b to the archive and the handler. It does
// not wait for the end of the work. After an error, the caller drops the
// partition.
func (a *Analyzer) handleLog(
	ctx context.Context, lp *logPart, b kafkalog.Batch, work *crew,
) (oldest time.Time, err error) {
	k := streamKey{b.Partition, lp.stream}
	recs := b.Records
	for len(recs) > 0 && recs[0].Seq <= a.pos[k] {
		recs = recs[1:]
	}
	if len(recs) == 0 {
		return oldest, nil
	}
	if recs[0].Seq > a.pos[k]+1 {
		a.missed(ctx, k, max(a.pos[k], lp.done), recs[0].Seq-1)
	}
	now := time.Now()
	// Before resolve: the archive needs the references to the payloads.
	unread, err := a.resolve(k.p, [][]*ingest.Event{lp.archive(recs, now)})
	if err != nil {
		return oldest, err
	}
	ad := a.pending[k]
	mark := a.marks[k.p][k.s]
	for _, r := range recs {
		ev := r.Event
		if ev == nil {
			a.bad(&ingest.Event{Partition: k.p}, r.Err)
			continue
		}
		if r.Seq <= lp.done {
			continue
		}
		if ad == nil {
			ad = &advance{l: a.held[k.p]}
			a.pending[k] = ad
		}
		if r.Seq > ad.seq {
			ad.received = r.Time
		}
		if len(ev.Deliveries) > 0 {
			work.wg.Wait() // their events can be in work
			a.h.Deliver(ev.Deliveries, a.handled)
			continue
		}
		oldest = earlier(oldest, ev.Received)
		a.event(ev, unread[ev], Work{Partition: k.p, Detect: r.Seq > mark}, ad, work)
	}
	last := recs[len(recs)-1].Seq
	if ad != nil {
		ad.seq = max(ad.seq, last)
	}
	a.pos[k], a.active[k] = last, now
	return oldest, nil
}

// archive adds the records to the open segment. It gives the events that are
// not processed yet.
func (lp *logPart) archive(recs []kafkalog.Record, now time.Time) (evs []*ingest.Event) {
	for _, r := range recs {
		if r.Event == nil {
			continue
		}
		lp.tail.Add(r.Seq, r.Event, r.Data, now)
		if r.Seq > lp.done {
			evs = append(evs, r.Event)
		}
	}
	return evs
}

// sealTails hands the segments that are due to their uploaders. The reads of
// a partition stop while its uploader is behind.
func (a *Analyzer) sealTails(now time.Time) {
	var total, most int64
	var largest *archive.Tail
	for p, lp := range a.logs {
		ok := lp.tail.Seal(a.cfg.Compact.MaxBytes, a.cfg.ArchiveEvery, now)
		a.cfg.Log.Pause(p, !ok)
		if lp.tail.Lost() {
			a.fail("archive", a.held[p], archive.ErrLeaseLost)
			continue
		}
		n := lp.tail.Size()
		if total += n; n > most {
			most, largest = n, lp.tail
		}
	}
	if total > tailMemory && largest != nil {
		largest.Seal(1, 0, now)
	}
}

// earlier is the earlier of two times; a zero time is none.
func earlier(x, y time.Time) time.Time {
	if x.IsZero() || (!y.IsZero() && y.Before(x)) {
		return y
	}
	return x
}

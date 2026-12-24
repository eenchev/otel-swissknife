package cluster

import (
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/kafkalog"
	"github.com/eenchev/otel-swissknife/internal/par"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

const (
	// streamsTTL is how long Main uses a list of the streams of the archive.
	// The running ingestors tell their streams in their status: the list is
	// for the boots that ended.
	streamsTTL = 5 * time.Minute
	// quietTTL is how long Main does not look at a stream of a boot that
	// ended, once the analyzers processed all its segments.
	quietTTL = 5 * time.Minute
	// backlogParallel is the most streams that Main reads at the same time.
	backlogParallel = 64
)

// streamKey is one stream of one partition.
type streamKey struct {
	p int
	s archive.Stream
}

// backlogs finds the backlog of all streams of the archive. A running
// ingestor tells the backlog of its own streams in its status, so the reads
// of Main do not grow with the partitions times the ingestors. Main reads
// only the streams that no running ingestor tells: of boots that ended with
// a backlog, and of ingestors of an older version. One read runs at a time.
type backlogs struct {
	ar *archive.Archive
	// log is the Kafka log of the ingestors (nil: they write segments).
	log *kafkalog.Log
	// limit is the most pending segments that a read of one stream reads.
	limit  int
	listed time.Time
	known  map[streamKey]bool // the streams of the last list
	quiet  map[streamKey]quiet
}

// quiet is a stream without a backlog, of a boot that ended.
type quiet struct {
	b    archive.Backlog
	next time.Time
}

// read returns the streams of each partition, in name order, and the error
// of each partition whose streams are not complete.
func (b *backlogs) read(ctx context.Context, now time.Time, ins []Instance) ([][]archive.Backlog, []error) {
	n := b.ar.Partitions()
	out, errs := make([][]archive.Backlog, n), make([]error, n)
	if err := b.list(ctx, now); err != nil {
		for p := range errs {
			errs[p] = err
		}
	}
	todo := map[streamKey]bool{}
	for k := range b.known {
		todo[k] = true
	}
	running := map[archive.Stream]bool{} // an older version: it tells no backlog
	for i := range ins {
		in := &ins[i]
		s := archive.Stream{Ingestor: in.Instance, Boot: in.Boot}
		live := in.Health == registry.HealthUp
		if in.Role != registry.RoleIngestor {
			continue
		}
		if in.progress == nil {
			running[s] = in.Health != registry.HealthOffline
			continue
		}
		for _, p := range *in.progress {
			if p.Partition < 0 || p.Partition >= n {
				continue
			}
			k := streamKey{p.Partition, s}
			switch {
			case live:
				out[k.p] = append(out[k.p], p.Backlog(s))
				delete(todo, k)
				delete(b.quiet, k)
			case in.Updated.After(b.listed):
				todo[k] = true // the list can miss it
			}
		}
	}
	b.stored(ctx, now, todo, running, out, errs)
	b.kafka(ctx, out, errs)
	for _, bs := range out {
		slices.SortFunc(bs, func(x, y archive.Backlog) int { return strings.Compare(x.String(), y.String()) })
	}
	return out, errs
}

// kafkaTimeout is the longest time for the answers of the brokers.
const kafkaTimeout = 3 * time.Second

// kafka adds the backlog of each partition of the Kafka log to out.
func (b *backlogs) kafka(ctx context.Context, out [][]archive.Backlog, errs []error) {
	if b.log == nil {
		return
	}
	n := len(out)
	cps, cerrs := make([]archive.Checkpoint, n), make([]error, n)
	par.Each(n, backlogParallel, func(p int) { cps[p], cerrs[p] = b.ar.Checkpoint(ctx, p, b.log.Stream()) })
	// Without the brokers, the client tries again for a long time: the page
	// must not wait for it.
	ctx, cancel := context.WithTimeout(ctx, kafkaTimeout)
	defer cancel()
	bs, err := b.log.Backlogs(ctx, cps)
	for p := range out {
		if e := errors.Join(cerrs[p], err); e != nil {
			errs[p] = errors.Join(errs[p], e)
			continue
		}
		out[p] = append(out[p], bs[p])
	}
}

// stored reads the backlog of the streams of todo from the archive and adds
// them to out.
func (b *backlogs) stored(
	ctx context.Context, now time.Time, todo map[streamKey]bool, running map[archive.Stream]bool,
	out [][]archive.Backlog, errs []error,
) {
	var ks []streamKey
	for k := range todo {
		if q, ok := b.quiet[k]; ok && now.Before(q.next) && !running[k.s] {
			out[k.p] = append(out[k.p], q.b)
			continue
		}
		ks = append(ks, k)
	}
	bs, berrs := make([]archive.Backlog, len(ks)), make([]error, len(ks))
	par.Each(len(ks), backlogParallel, func(i int) {
		bs[i], berrs[i] = b.ar.Backlog(ctx, ks[i].p, ks[i].s, b.limit)
	})
	for i, k := range ks {
		if berrs[i] != nil {
			errs[k.p] = errors.Join(errs[k.p], berrs[i])
			continue
		}
		out[k.p] = append(out[k.p], bs[i])
		delete(b.quiet, k)
		if bs[i].Segments == 0 {
			// Not all of them at the same time.
			wait := quietTTL/2 + time.Duration(rand.Int64N(int64(quietTTL/2))) //nolint:gosec // no secret
			b.quiet[k] = quiet{bs[i], now.Add(wait)}
		}
	}
}

// list reads the names of the streams of all partitions, when it is time.
func (b *backlogs) list(ctx context.Context, now time.Time) error {
	if !b.listed.IsZero() && now.Sub(b.listed) < streamsTTL {
		return nil
	}
	n := b.ar.Partitions()
	ss, errs := make([][]archive.Stream, n), make([]error, n)
	par.Each(n, backlogParallel, func(p int) { ss[p], errs[p] = b.ar.Streams(ctx, p) })
	if err := errors.Join(errs...); err != nil {
		return err
	}
	b.listed, b.known = now, map[streamKey]bool{}
	for p := range ss {
		for _, s := range ss[p] {
			if s.Ingestor != archive.KafkaStream { // see kafka
				b.known[streamKey{p, s}] = true
			}
		}
	}
	for k := range b.quiet {
		if !b.known[k] { // the retention removed the stream
			delete(b.quiet, k)
		}
	}
	return nil
}

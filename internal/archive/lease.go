package archive

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/eenchev/otel-swissknife/internal/objstore"
)

var (
	// ErrLeased means another analyzer holds a valid lease.
	ErrLeased = errors.New("archive: the partition has another lease")
	// ErrLeaseLost means the lease expired or another analyzer took it:
	// stop the work on the partition.
	ErrLeaseLost = errors.New("archive: the lease is lost")
)

// Lease gives one analyzer boot the right to process a partition, to
// advance its checkpoints and to compact and expire its segments. Each
// new holder has a higher epoch. The holder must renew the lease before
// it expires. The expiry uses the clocks of the analyzers: keep their
// clocks in sync (NTP), and keep the TTL much longer than the clock skew.
type Lease struct {
	Version   int       `json:"version"`
	Tenant    string    `json:"tenant_id"`
	Partition int       `json:"partition"`
	Analyzer  Instance  `json:"analyzer"`
	Epoch     uint64    `json:"epoch"`
	Acquired  time.Time `json:"acquired"`
	Renewed   time.Time `json:"renewed"`
	Expires   time.Time `json:"expires"`
	etag      string
}

func (a *Archive) leaseKey(p int) string { return a.key("leases", part(p)+".json") }

func (a *Archive) checkPartition(p int) error {
	if p < 0 || p >= a.layout.Partitions {
		return fmt.Errorf("archive: partition %d: the archive has %d", p, a.layout.Partitions)
	}
	return nil
}

// Acquire takes the lease of partition p for the analyzer boot owner,
// for ttl. It takes a free or expired lease, and renews a lease that
// owner holds already. ErrLeased when another analyzer holds it.
func (a *Archive) Acquire(
	ctx context.Context, p int, owner Instance, ttl time.Duration, now time.Time,
) (*Lease, error) {
	if err := a.checkPartition(p); err != nil {
		return nil, err
	}
	if err := owner.check("analyzer"); err != nil {
		return nil, err
	}
	key := a.leaseKey(p)
	var cur Lease
	etag, err := a.getJSONTag(ctx, key, &cur)
	if err != nil && !errors.Is(err, objstore.ErrNotFound) {
		return nil, err
	}
	l := &Lease{
		Version: Version, Tenant: a.tenant, Partition: p, Analyzer: owner, Epoch: 1,
		Acquired: now.UTC(), Renewed: now.UTC(), Expires: now.Add(ttl).UTC(),
	}
	if err == nil {
		if cur.Analyzer != owner && now.Before(cur.Expires) {
			return nil, fmt.Errorf("%w: %s (boot %s) until %s", ErrLeased, cur.Analyzer.ID, cur.Analyzer.Boot,
				cur.Expires.Format(time.RFC3339))
		}
		if cur.Analyzer == owner {
			l.Epoch, l.Acquired = cur.Epoch, cur.Acquired
		} else {
			l.Epoch = cur.Epoch + 1
		}
	}
	data, merr := jsonBytes(l)
	if merr != nil {
		return nil, merr
	}
	var o objstore.Object
	if errors.Is(err, objstore.ErrNotFound) {
		o, err = a.st.Create(ctx, key, data)
	} else {
		o, err = a.st.Replace(ctx, key, data, etag)
	}
	if errors.Is(err, objstore.ErrExists) || errors.Is(err, objstore.ErrConflict) {
		return nil, fmt.Errorf("%w: another analyzer took it first", ErrLeased)
	}
	if err != nil {
		return nil, err
	}
	l.etag = o.ETag
	return l, nil
}

// Renew extends the lease by ttl. ErrLeaseLost when the lease expired
// or another analyzer took it.
func (a *Archive) Renew(ctx context.Context, l *Lease, ttl time.Duration, now time.Time) error {
	if !now.Before(l.Expires) {
		return fmt.Errorf("%w: it expired at %s", ErrLeaseLost, l.Expires.Format(time.RFC3339))
	}
	next := *l
	next.Renewed, next.Expires = now.UTC(), now.Add(ttl).UTC()
	data, err := jsonBytes(next)
	if err != nil {
		return err
	}
	o, err := a.st.Replace(ctx, a.leaseKey(l.Partition), data, l.etag)
	if errors.Is(err, objstore.ErrConflict) {
		return fmt.Errorf("%w: another analyzer took it", ErrLeaseLost)
	}
	if err != nil {
		return err
	}
	*l = next
	l.etag = o.ETag
	return nil
}

// Release gives the lease up: it expires now.
func (a *Archive) Release(ctx context.Context, l *Lease, now time.Time) error {
	next := *l
	next.Expires = now.UTC()
	data, err := jsonBytes(next)
	if err != nil {
		return err
	}
	_, err = a.st.Replace(ctx, a.leaseKey(l.Partition), data, l.etag)
	if errors.Is(err, objstore.ErrConflict) {
		return nil // somebody else has it already
	}
	return err
}

// Leases returns the stored lease of each partition that has one, for
// the operator views. A lease whose Expires is in the past is free.
func (a *Archive) Leases(ctx context.Context) ([]Lease, error) {
	var out []Lease
	for p := range a.layout.Partitions {
		var l Lease
		err := a.getJSON(ctx, a.leaseKey(p), &l)
		if errors.Is(err, objstore.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, nil
}

// held checks that l is still the stored lease and not expired: the
// fencing check before each durable step of the holder.
func (a *Archive) held(ctx context.Context, l *Lease, now time.Time) error {
	if !now.Before(l.Expires) {
		return fmt.Errorf("%w: it expired at %s", ErrLeaseLost, l.Expires.Format(time.RFC3339))
	}
	var cur Lease
	if err := a.getJSON(ctx, a.leaseKey(l.Partition), &cur); err != nil {
		return err
	}
	if cur.Epoch != l.Epoch || cur.Analyzer != l.Analyzer {
		return fmt.Errorf("%w: %s holds epoch %d", ErrLeaseLost, cur.Analyzer.ID, cur.Epoch)
	}
	return nil
}

// Checkpoint is the progress of the analyzers on one writer stream of a
// partition: all segments up to Seq are processed, and their results
// are durable. Analyzer is the processing identity; Stream is the source
// identity.
type Checkpoint struct {
	Version   int `json:"version"`
	Partition int `json:"partition"`
	Stream
	Seq      uint64    `json:"seq"`
	Events   uint64    `json:"events"`
	Analyzer Instance  `json:"analyzer"`
	Epoch    uint64    `json:"epoch"`
	Updated  time.Time `json:"updated"`
	etag     string
}

func (a *Archive) cpKey(p int, s Stream) string { return a.key("cp", part(p), s.String()+".json") }

// Checkpoint reads the checkpoint of stream s in partition p; the zero
// Checkpoint (Seq 0) when the stream has none.
func (a *Archive) Checkpoint(ctx context.Context, p int, s Stream) (Checkpoint, error) {
	var cp Checkpoint
	etag, err := a.getJSONTag(ctx, a.cpKey(p, s), &cp)
	if errors.Is(err, objstore.ErrNotFound) {
		return Checkpoint{Version: Version, Partition: p, Stream: s}, nil
	}
	cp.etag = etag
	return cp, err
}

// Advance moves the checkpoint of stream s to seq, after the results of
// all segments up to seq are durable. events is the count of events that
// the step processed. A checkpoint never moves back: a seq at or before
// the stored one is no error and changes nothing (a duplicate run). It
// needs the lease of the partition (ErrLeaseLost).
func (a *Archive) Advance(ctx context.Context, l *Lease, s Stream, seq, events uint64, now time.Time) error {
	if err := a.held(ctx, l, now); err != nil {
		return err
	}
	cp, err := a.Checkpoint(ctx, l.Partition, s)
	if err != nil {
		return err
	}
	if cp.Epoch > l.Epoch {
		return fmt.Errorf("%w: the checkpoint has epoch %d", ErrLeaseLost, cp.Epoch)
	}
	if seq <= cp.Seq {
		return nil
	}
	etag := cp.etag
	cp.Seq, cp.Events, cp.Analyzer, cp.Epoch, cp.Updated = seq, cp.Events+events, l.Analyzer, l.Epoch, now.UTC()
	data, err := jsonBytes(cp)
	if err != nil {
		return err
	}
	if etag == "" {
		_, err = a.st.Create(ctx, a.cpKey(l.Partition, s), data)
	} else {
		_, err = a.st.Replace(ctx, a.cpKey(l.Partition, s), data, etag)
	}
	if errors.Is(err, objstore.ErrExists) || errors.Is(err, objstore.ErrConflict) {
		return fmt.Errorf("%w: another analyzer moved the checkpoint", ErrLeaseLost)
	}
	return err
}

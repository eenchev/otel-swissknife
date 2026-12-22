// Package leader elects one leader between the replicas of Main
// (docs/high-availability.md). The replicas compete for one lease object
// in the shared storage, with the conditional writes of objstore: they
// need no connection to each other.
//
// The times never compare the clocks of two processes. A standby takes the
// lease when the object did not change for a full TTL on its own clock.
// The leader stops earlier: when 4/5 of the TTL went by since it started
// its last good renewal. Fence keeps its late writes out of the storage.
package leader

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/objstore"
)

// Version is the schema version of the lease.
const Version = 1

// maxLease is the largest lease object.
const maxLease = 16 << 10

// ErrLost means that this process does not lead any more.
var ErrLost = errors.New("leader: the lease is lost")

// record is the lease object.
type record struct {
	Version  int    `json:"version"`
	Instance string `json:"instance_id"`
	Boot     string `json:"boot_id"`
	// Pod is the Kubernetes pod of the leader (Elector.Pod).
	Pod string `json:"pod_uid,omitempty"`
	// Epoch goes up by one with each new leader.
	Epoch uint64 `json:"epoch"`
	// Renewed makes each renewal a new object. It is only information:
	// no process compares it with its own clock.
	Renewed time.Time     `json:"renewed"`
	TTL     time.Duration `json:"ttl_ns"`
	// Released is set when the leader gave the lease up.
	Released bool `json:"released,omitempty"`
}

// Timing are the times of the election.
type Timing struct {
	// Interval is the time between two renewals, and between two looks of a
	// standby. Timeout limits each request to the storage.
	Interval, Timeout time.Duration
	// Threshold is how many checks in a row a dead leader misses before a
	// standby replaces it.
	Threshold int
}

// TTL is how long a lease that nobody renews stays valid.
func (t Timing) TTL() time.Duration { return time.Duration(t.Threshold) * (t.Interval + t.Timeout) }

// Elector is one candidate. Acquire, Hold and Release run one at a time;
// Leading and Stats are safe at any time.
type Elector struct {
	// Pod is the UID of the own Kubernetes pod; empty elsewhere. Kubernetes
	// starts a container of a pod only after the one before it ended. Thus
	// a new process can take the lease of its own pod at once. Set it
	// before Acquire.
	Pod string

	st             objstore.Store
	key            string
	instance, boot string
	timing         Timing
	ttl            time.Duration

	mu sync.Mutex
	// held is the lease of this process; nil on a standby.
	held *record
	etag string
	// renewed is the start of the last good write of this leader.
	renewed time.Time
	// seen is the last lease of another process that this one read, and
	// since when it did not change.
	seen struct {
		etag  string
		since time.Time
		rec   record
	}
	changes, failures uint64
	failing           bool
}

// New returns the candidate instance (with its boot) for the leader of
// role in tenant.
func New(st objstore.Store, tenant, role, instance, boot string, t Timing) (*Elector, error) {
	for kind, id := range map[string]string{"tenant": tenant, "role": role, "instance": instance, "boot": boot} {
		if err := objstore.CheckPart(kind, id); err != nil {
			return nil, err
		}
	}
	return &Elector{
		st: st, key: leaseKey(tenant, role), instance: instance, boot: boot, timing: t, ttl: t.TTL(),
	}, nil
}

func leaseKey(tenant, role string) string { return "leader/v1/" + tenant + "/" + role + ".json" }

// limit is how long a leader leads after the start of its last good write.
func (e *Elector) limit() time.Duration { return e.ttl / 5 * 4 }

// Leading tells whether this process has the lease now.
func (e *Elector) Leading() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.leading()
}

func (e *Elector) leading() bool { return e.held != nil && e.left() > 0 }

// left is how long this leader can still lead without a renewal. The
// monotonic clock stops while a virtual machine is suspended, thus the wall
// clock counts too.
func (e *Elector) left() time.Duration {
	now := time.Now()
	return e.limit() - max(now.Sub(e.renewed), now.Round(0).Sub(e.renewed.Round(0)))
}

// Stats is the state of the election as this process sees it.
type Stats struct {
	Leading bool
	// Epoch counts the leaders; 0 before the first look at the lease.
	Epoch uint64
	// Age is the time since the last good renewal (the leader), or since
	// this process saw the lease change (a standby).
	Age time.Duration
	// Changes counts the new leaders after the first one that this process
	// saw. Failures counts the failed reads and writes of the lease.
	Changes, Failures uint64
}

// Stats returns the state now.
func (e *Elector) Stats() Stats {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := Stats{Leading: e.leading(), Epoch: e.seen.rec.Epoch, Changes: e.changes, Failures: e.failures}
	since := e.seen.since
	if e.held != nil {
		s.Epoch, since = e.held.Epoch, e.renewed
	}
	if !since.IsZero() {
		s.Age = time.Since(since)
	}
	return s
}

// Acquire waits until this process leads, or ctx ends. A storage error does
// not end the wait.
func (e *Elector) Acquire(ctx context.Context) error {
	for {
		ok, err := e.try(ctx)
		if ctx.Err() == nil {
			e.note(ctx, err)
		}
		if ok {
			return nil
		}
		if err := sleep(ctx, e.timing.Interval); err != nil {
			return err
		}
	}
}

// try takes the lease when it is free: never used, released, not changed
// for its TTL, or of an earlier process of the own pod.
func (e *Elector) try(ctx context.Context) (bool, error) {
	start := time.Now()
	cur, etag, err := e.read(ctx)
	if errors.Is(err, objstore.ErrNotFound) {
		return e.take(ctx, start, 1, "")
	}
	if err != nil {
		return false, err
	}
	e.look(cur, etag)
	if e.mine(cur) && !cur.Released { // the answer to its own write was lost
		return e.take(ctx, start, cur.Epoch, etag)
	}
	dead := e.Pod != "" && cur.Pod == e.Pod
	if !cur.Released && !dead && time.Since(e.seen.since) < max(e.ttl, cur.TTL) {
		return false, nil
	}
	return e.take(ctx, start, cur.Epoch+1, etag)
}

// look notes a lease that this process read. The time starts after the
// read: the holder wrote the lease before it.
func (e *Elector) look(cur record, etag string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if etag == e.seen.etag {
		return
	}
	if e.seen.rec.Epoch != 0 && cur.Epoch != e.seen.rec.Epoch {
		e.changes++
	}
	e.seen.etag, e.seen.since, e.seen.rec = etag, time.Now(), cur
}

// take writes the lease of this process over the object etag; "" creates
// it. start is the time before the attempt.
func (e *Elector) take(ctx context.Context, start time.Time, epoch uint64, etag string) (bool, error) {
	rec := record{Version: Version, Instance: e.instance, Boot: e.boot, Pod: e.Pod, Epoch: epoch, TTL: e.ttl}
	tag, err := e.write(ctx, rec, etag)
	if errors.Is(err, objstore.ErrConflict) || errors.Is(err, objstore.ErrExists) {
		return false, nil // another one was first
	}
	if err != nil {
		return false, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.seen.rec.Epoch != 0 && epoch != e.seen.rec.Epoch {
		e.changes++
	}
	e.held, e.etag, e.renewed = &rec, tag, start
	e.seen.etag, e.seen.since, e.seen.rec = tag, start, rec
	return true, nil
}

// Hold renews the lease until ctx ends (nil) or the lease is lost
// (ErrLost).
func (e *Elector) Hold(ctx context.Context) error {
	wait := e.timing.Interval
	for {
		e.mu.Lock()
		left := e.left()
		e.mu.Unlock()
		if left <= 0 {
			e.drop()
			return fmt.Errorf("%w: no good renewal for %s", ErrLost, e.limit())
		}
		if sleep(ctx, min(wait, left)) != nil {
			return nil //nolint:nilerr // the end of ctx is the normal end
		}
		if !e.Leading() {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, left)
		err := e.renew(cctx)
		cancel()
		if ctx.Err() != nil {
			return nil //nolint:nilerr // the end of ctx is the normal end
		}
		e.note(ctx, err)
		if errors.Is(err, ErrLost) {
			e.drop()
			return err
		}
		wait = e.timing.Interval
		if err != nil {
			wait /= 3 // try again soon: the limit is near
		}
	}
}

// renew writes the lease again. A conflict can come from an earlier write
// of this process whose answer was lost: then the lease is still its own.
func (e *Elector) renew(ctx context.Context) error {
	e.mu.Lock()
	rec, etag := *e.held, e.etag
	e.mu.Unlock()
	start := time.Now()
	tag, err := e.write(ctx, rec, etag)
	if errors.Is(err, objstore.ErrConflict) {
		var cur record
		cur, etag, err = e.read(ctx)
		if errors.Is(err, objstore.ErrNotFound) || (err == nil && (!e.mine(cur) || cur.Epoch != rec.Epoch)) {
			return fmt.Errorf("%w: another process took it", ErrLost)
		}
		if err != nil {
			return err
		}
		tag, err = e.write(ctx, rec, etag)
	}
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.etag, e.renewed = tag, start
	return nil
}

// Release gives the lease up: a standby takes it at its next look. Call it
// when all work of the leader is done. It does nothing when the lease is
// lost.
func (e *Elector) Release(ctx context.Context) error {
	if !e.Leading() {
		e.drop()
		return nil
	}
	if err := e.renew(ctx); err != nil { // the newest etag, also after a lost answer
		e.drop()
		return err
	}
	e.mu.Lock()
	rec, etag := *e.held, e.etag
	e.mu.Unlock()
	rec.Released = true
	_, err := e.write(ctx, rec, etag)
	e.drop()
	return err
}

func (e *Elector) drop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.held, e.etag = nil, ""
}

func (e *Elector) mine(r record) bool { return r.Instance == e.instance && r.Boot == e.boot }

func (e *Elector) read(ctx context.Context) (record, string, error) {
	ctx, cancel := context.WithTimeout(ctx, e.timing.Timeout)
	defer cancel()
	return readLease(ctx, e.st, e.key)
}

func readLease(ctx context.Context, st objstore.Store, key string) (record, string, error) {
	data, o, err := st.Get(ctx, key, maxLease)
	if err != nil {
		return record{}, "", err
	}
	var r record
	if err := json.Unmarshal(data, &r); err != nil {
		return record{}, "", fmt.Errorf("leader: %s: %w", key, err)
	}
	if r.Version != Version {
		return record{}, "", fmt.Errorf("leader: %s has version %d, this process knows %d", key, r.Version, Version)
	}
	return r, o.ETag, nil
}

// Epoch reads the number of the current leader of role; 0 when no leader
// was elected yet.
func Epoch(ctx context.Context, st objstore.Store, tenant, role string) (uint64, error) {
	r, _, err := readLease(ctx, st, leaseKey(tenant, role))
	if errors.Is(err, objstore.ErrNotFound) {
		return 0, nil
	}
	return r.Epoch, err
}

func (e *Elector) write(ctx context.Context, r record, etag string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, e.timing.Timeout)
	defer cancel()
	r.Renewed = time.Now().UTC()
	data, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	var o objstore.Object
	if etag == "" {
		o, err = e.st.Create(ctx, e.key, data)
	} else {
		o, err = e.st.Replace(ctx, e.key, data, etag)
	}
	return o.ETag, err
}

// note counts a failure, and logs only the first one in a row.
func (e *Elector) note(ctx context.Context, err error) {
	e.mu.Lock()
	first := err != nil && !e.failing
	e.failing = err != nil
	if err != nil {
		e.failures++
	}
	e.mu.Unlock()
	if first {
		slog.WarnContext(ctx, "leader election: the lease", "err", err)
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

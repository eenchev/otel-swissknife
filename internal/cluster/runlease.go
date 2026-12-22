package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/eenchev/otel-swissknife/internal/objstore"
)

// The lease of the replays that repeat until stopped. Nobody can stop such
// a replay when Main is gone, thus Main renews one lease for all of them,
// and each ingestor stops its own when the lease does not change for its
// TTL. A replay that ends by itself needs no lease.

// MinRunLease is the shortest TTL of the lease.
const MinRunLease = time.Minute

// RunLease is the TTL of the lease for the status interval of the setup.
func RunLease(every time.Duration) time.Duration { return max(MinRunLease, 3*every) }

func (c *Commands) leaseKey() string { return "cmd/v1/" + c.tenant + "/replay-lease.json" }

// RenewRuns renews the lease (Main only).
func (c *Commands) RenewRuns(ctx context.Context, now time.Time) error {
	b, err := json.Marshal(map[string]any{"version": CommandVersion, "renewed": now.UTC()})
	if err != nil {
		return err
	}
	_, err = c.st.Put(ctx, c.leaseKey(), b)
	return err
}

// leaseWatch is what an ingestor saw of the lease, in its own clock: the
// clocks of Main and the ingestor can differ.
type leaseWatch struct {
	etag    string
	changed time.Time
	read    time.Time
}

// watchLease stops the replays that repeat until stopped when Main does
// not renew the lease. It reads nothing while no such replay runs.
func (r *Runner) watchLease(ctx context.Context, now time.Time) {
	if !r.Exec.Endless() {
		r.lease = leaseWatch{}
		return
	}
	ttl, l := max(r.LeaseTTL, MinRunLease), &r.lease
	if l.changed.IsZero() {
		l.changed = now
	}
	if now.Sub(l.read) < ttl/6 {
		return
	}
	l.read = now
	obj, err := r.C.st.Head(ctx, r.C.leaseKey())
	switch {
	case err == nil && obj.ETag != l.etag:
		l.etag, l.changed = obj.ETag, now
	case err != nil && !errors.Is(err, objstore.ErrNotFound):
		slog.WarnContext(ctx, "commands: read the lease of the replays", "err", err)
	}
	if now.Sub(l.changed) > ttl {
		why := fmt.Sprintf("stopped: Main did not renew the lease for %s", ttl)
		slog.WarnContext(ctx, "commands: replays without an end", "msg", why)
		r.Exec.StopEndless(why)
	}
}

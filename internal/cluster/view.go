package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/cached"
	"github.com/eenchev/otel-swissknife/internal/par"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

// Instance is one process boot as Main sees it: its snapshot, its health
// and its decoded details.
type Instance struct {
	registry.Entry
	Details *Details `json:"details,omitempty"`
	// Partial is set when the details cannot be decoded.
	Partial string `json:"partial,omitempty"`
}

// Partition is the state of one archive partition: its lease and the
// backlog of each stream.
type Partition struct {
	Partition  int    `json:"partition"`
	Holder     string `json:"holder,omitempty"`
	HolderBoot string `json:"holder_boot,omitempty"`
	Epoch      uint64 `json:"epoch,omitempty"`
	// Leased is false when the lease is free or expired.
	Leased  bool              `json:"leased"`
	Expires time.Time         `json:"expires,omitzero"`
	Streams []archive.Backlog `json:"streams"`
	// PendingEvents sums the pending events of the streams.
	PendingEvents int `json:"pending_events"`
}

// Snapshot is the cluster view at one time.
type Snapshot struct {
	Read       time.Time   `json:"read"`
	Instances  []Instance  `json:"instances"`
	Partitions []Partition `json:"partitions"`
	// Errors are the snapshots and partitions that Main could not read.
	Errors []string `json:"errors,omitempty"`
	// Unreadable are the instances whose status Main could not read.
	Unreadable []*registry.UnreadableError `json:"-"`
}

// View reads the cluster state for Main, at most once per TTL: many API
// calls make one read of the shared storage.
type View struct {
	reg *registry.Registry
	ar  *archive.Archive
	// ForgetAfter removes the offline snapshots that are older (0: keep).
	ForgetAfter time.Duration
	// BacklogLimit is the most pending segments that one stream reads.
	BacklogLimit int
	// Streams keeps the stream names of each partition.
	Streams archive.StreamCache
	last    cached.Value[*Snapshot]
	pruned  time.Time // only the reads use it, one at a time
}

// NewView makes the view; ttl is the longest age of a cached read.
func NewView(reg *registry.Registry, ar *archive.Archive, ttl time.Duration) *View {
	return &View{reg: reg, ar: ar, last: cached.Value[*Snapshot]{TTL: ttl}, ForgetAfter: 24 * time.Hour, BacklogLimit: 100}
}

// Get returns the newest snapshot, read again when it is older than the
// TTL. A failed read keeps the old snapshot, with the error in Errors.
func (v *View) Get(ctx context.Context, now time.Time) (*Snapshot, error) {
	s, ok, err := v.last.Get(ctx, now, func(ctx context.Context) (*Snapshot, error) { return v.read(ctx, now) })
	if !ok {
		return nil, err
	}
	if err != nil {
		old := *s
		old.Errors = append(slices.Clone(old.Errors), "read: "+err.Error())
		return &old, nil //nolint:nilerr // the error is in Errors
	}
	return s, nil
}

// Fresh reads the instances now, without the cache and the partitions.
// Other than Get, a failed read is an error: the preflight must not use
// an old membership.
func (v *View) Fresh(ctx context.Context, now time.Time) (*Snapshot, error) {
	s, _, err := v.instances(ctx, now)
	return s, err
}

func (v *View) instances(ctx context.Context, now time.Time) (*Snapshot, []registry.Entry, error) {
	entries, bad, err := v.reg.Load(ctx, now)
	if err != nil {
		return nil, nil, err
	}
	s := &Snapshot{Read: now, Instances: make([]Instance, 0, len(entries))}
	for _, e := range bad {
		s.Errors = append(s.Errors, e.Error())
		var u *registry.UnreadableError
		if errors.As(e, &u) {
			s.Unreadable = append(s.Unreadable, u)
		}
	}
	for _, e := range entries {
		s.Instances = append(s.Instances, decode(e))
	}
	return s, entries, nil
}

func (v *View) read(ctx context.Context, now time.Time) (*Snapshot, error) {
	s, entries, err := v.instances(ctx, now)
	if err != nil {
		return nil, err
	}
	v.prune(ctx, entries, now, s)
	if s.Partitions, err = v.partitions(ctx, now); err != nil {
		s.Errors = append(s.Errors, "partitions: "+err.Error())
	}
	return s, nil
}

// prune removes the old offline snapshots, at most once per hour.
func (v *View) prune(ctx context.Context, es []registry.Entry, now time.Time, s *Snapshot) {
	if v.ForgetAfter <= 0 || now.Sub(v.pruned) < time.Hour {
		return
	}
	v.pruned = now
	if _, err := v.reg.Prune(ctx, es, v.ForgetAfter); err != nil {
		s.Errors = append(s.Errors, "prune: "+err.Error())
	}
}

func decode(e registry.Entry) Instance {
	in := Instance{Entry: e}
	if len(e.Details) > 0 {
		var d Details
		if err := json.Unmarshal(e.Details, &d); err != nil {
			in.Partial = "details: " + err.Error()
		} else {
			in.Details = &d
		}
	}
	in.Entry.Details = nil // decoded once, in Details
	return in
}

// partParallel is the most partitions, and the most streams of each, that
// a read of the cluster state reads at the same time.
const partParallel = 8

// partitions reads the lease and the backlog of each partition.
func (v *View) partitions(ctx context.Context, now time.Time) ([]Partition, error) {
	leases, err := v.ar.Leases(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Partition, v.ar.Partitions())
	for i := range out {
		out[i] = Partition{Partition: i, Streams: []archive.Backlog{}}
	}
	for _, l := range leases {
		p := &out[l.Partition]
		p.Holder, p.HolderBoot, p.Epoch, p.Expires = l.Analyzer.ID, l.Analyzer.Boot, l.Epoch, l.Expires
		p.Leased = now.Before(l.Expires)
	}
	errs := make([]error, len(out))
	par.Each(len(out), partParallel, func(i int) { errs[i] = v.backlog(ctx, &out[i]) })
	return out, errors.Join(errs...)
}

func (v *View) backlog(ctx context.Context, p *Partition) error {
	streams, err := v.Streams.Get(ctx, v.ar, p.Partition)
	if err != nil {
		return err
	}
	bs, errs := make([]archive.Backlog, len(streams)), make([]error, len(streams))
	par.Each(len(streams), partParallel, func(i int) {
		bs[i], errs[i] = v.ar.Backlog(ctx, p.Partition, streams[i], v.BacklogLimit)
	})
	if err := errors.Join(errs...); err != nil {
		return err
	}
	p.Streams = append(p.Streams, bs...)
	for _, b := range bs {
		p.PendingEvents += b.Events
	}
	return nil
}

// Filter selects instances.
type Filter struct {
	Role, Health, Instance string
	// Current leaves out the older boots of each instance.
	Current bool
}

// Select returns the instances that match f, from offset, at most limit,
// and the total that match.
func (s *Snapshot) Select(f Filter, offset, limit int) (page []Instance, total int) {
	var out []Instance
	for _, in := range s.Instances {
		if (f.Role != "" && in.Role != f.Role) || (f.Health != "" && string(in.Health) != f.Health) ||
			(f.Instance != "" && in.Instance != f.Instance) || (f.Current && in.Older) {
			continue
		}
		out = append(out, in)
	}
	total = len(out)
	offset = min(max(offset, 0), total)
	end := total
	if limit > 0 {
		end = min(offset+limit, total)
	}
	return out[offset:end], total
}

// Package registry is the shared instance-status registry
// (docs/shared-storage.md). Each Main, ingestor and analyzer process
// writes a versioned snapshot of its status to its own key in the shared
// store. Main reads all snapshots to build its view of the cluster, also
// after a restart, and marks an instance stale or offline when its
// heartbeat stops.
package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/opstat"
	"github.com/eenchev/otel-swissknife/internal/par"
)

// Version is the schema version of a status snapshot.
const Version = 1

// Roles of the processes that publish a status.
const (
	RoleMain     = "main"
	RoleIngestor = "ingestor"
	RoleAnalyzer = "analyzer"
)

// States of a process.
const (
	StateStarting = "starting"
	StateReady    = "ready"
	StateDegraded = "degraded"
	StateStopping = "stopping"
	StateStopped  = "stopped"
)

// MaxSnapshot is the largest encoded snapshot.
const MaxSnapshot = 256 << 10

// Status is the snapshot of one process boot.
type Status struct {
	Version    int       `json:"version"`
	Tenant     string    `json:"tenant_id"`
	Instance   string    `json:"instance_id"`
	Role       string    `json:"role"`
	Boot       string    `json:"boot_id"`
	AppVersion string    `json:"app_version"`
	Revision   string    `json:"revision,omitempty"`
	Started    time.Time `json:"started"`
	Updated    time.Time `json:"updated"`
	// Interval is the heartbeat interval: Main uses it to find a stale
	// instance.
	Interval time.Duration `json:"interval_ns"`
	Live     bool          `json:"live"`
	Ready    bool          `json:"ready"`
	State    string        `json:"state"`
	Reason   string        `json:"reason,omitempty"`
	// SelfMetrics is the effective on/off state of each self-metrics
	// group.
	SelfMetrics map[string]bool `json:"self_metrics,omitempty"`
	// Details is the role-specific information: for an ingestor its
	// receivers, protocols, destinations and storage writes; for an
	// analyzer its partitions, leases, checkpoints and backlog.
	Details json.RawMessage `json:"details,omitempty"`
}

func (s *Status) check() error {
	if s.Version != Version {
		return fmt.Errorf("registry: status version %d, this reader knows %d", s.Version, Version)
	}
	for kind, id := range map[string]string{"tenant": s.Tenant, "instance": s.Instance, "boot": s.Boot} {
		if err := objstore.CheckPart(kind, id); err != nil {
			return err
		}
	}
	if !slices.Contains([]string{RoleMain, RoleIngestor, RoleAnalyzer}, s.Role) {
		return fmt.Errorf("registry: unknown role %q", s.Role)
	}
	return nil
}

func key(tenant, role, instance, boot string) string {
	return "status/v1/" + tenant + "/" + role + "/" + instance + "/" + boot + ".json"
}

// secretKey matches the names of fields that must never be in a
// snapshot.
var secretKey = regexp.MustCompile(`(?i)(pass(word)?|secret|token|authorization|api[-_]?key|credential|cookie|` +
	`private[-_]?key|bearer)`)

// Scrub removes, at any depth, each field whose name looks like a
// credential. The callers must not put secrets or telemetry payloads in
// the details; this is the second line of defense.
func Scrub(details json.RawMessage) (json.RawMessage, error) {
	if len(details) == 0 {
		return nil, nil
	}
	var v any
	if err := json.Unmarshal(details, &v); err != nil {
		return nil, fmt.Errorf("registry: details: %w", err)
	}
	return json.Marshal(scrub(v))
}

func scrub(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			if secretKey.MatchString(k) {
				delete(t, k)
				continue
			}
			t[k] = scrub(x)
		}
	case []any:
		for i, x := range t {
			t[i] = scrub(x)
		}
	}
	return v
}

// Publisher writes the snapshots of one process boot. Update never
// blocks: the newest snapshot replaces one that is not written yet. A
// background loop writes it, and writes it again each interval (the
// heartbeat). A failed write is tried again with a bounded backoff; it
// never fails the caller.
type Publisher struct {
	st       objstore.Store
	key      string
	interval time.Duration
	mu       sync.Mutex
	next     *Status
	last     Status
	wake     chan struct{}
	quit     chan struct{}
	done     chan struct{}
	// Stats are the counters of the publisher.
	Stats struct {
		Writes   int64
		Failures int64
		LastErr  string
	}
}

// NewPublisher starts the publisher of the process in first, which
// gives the identity (tenant, instance, role, boot) of all snapshots.
func NewPublisher(st objstore.Store, first Status, interval time.Duration) (*Publisher, error) {
	first.Version = Version
	if err := first.check(); err != nil {
		return nil, err
	}
	if interval <= 0 {
		interval = 10 * time.Second
	}
	first.Interval = interval
	p := &Publisher{
		st: st, key: key(first.Tenant, first.Role, first.Instance, first.Boot), interval: interval,
		last: first, next: &first, wake: make(chan struct{}, 1), quit: make(chan struct{}), done: make(chan struct{}),
	}
	go p.run()
	return p, nil
}

// Update sets the next snapshot. The identity, the build and the start
// time stay as they were at the start.
func (p *Publisher) Update(s Status) {
	p.mu.Lock()
	s.Version, s.Tenant, s.Instance, s.Role, s.Boot = Version, p.last.Tenant, p.last.Instance, p.last.Role, p.last.Boot
	s.Started, s.Interval, s.AppVersion, s.Revision = p.last.Started, p.interval, p.last.AppVersion, p.last.Revision
	p.next = &s
	p.mu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default: // a write is due already: it takes the newest snapshot
	}
}

func (p *Publisher) run() {
	defer close(p.done)
	// gap is the shortest time between two writes: many updates in a
	// short time make one write.
	gap := min(p.interval/4, time.Second)
	backoff := time.Duration(0)
	for {
		start := time.Now()
		if err := opstat.Task(context.Background(), "status", p.write); err != nil {
			backoff = min(max(2*backoff, time.Second), p.interval)
		} else {
			backoff = 0
		}
		// After a failure, wait for the backoff; an update does not
		// cut it short.
		if backoff > 0 {
			select {
			case <-p.quit:
				return
			case <-time.After(backoff):
			}
			continue
		}
		select {
		case <-p.quit:
			return
		case <-time.After(gap - time.Since(start)):
		}
		select {
		case <-p.quit:
			return
		case <-p.wake:
		case <-time.After(p.interval - time.Since(start)):
		}
	}
}

// write writes the newest snapshot (or the last one again, as the
// heartbeat).
func (p *Publisher) write() error {
	p.mu.Lock()
	s, n := p.last, p.next
	if n != nil {
		s = *n
	}
	p.mu.Unlock()
	s.Updated = time.Now().UTC()
	data, err := encode(s)
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), p.interval)
		_, err = p.st.Put(ctx, p.key, data)
		cancel()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err != nil {
		p.Stats.Failures++
		p.Stats.LastErr = err.Error()
		return err
	}
	p.Stats.Writes++
	p.last = s
	if p.next == n {
		p.next = nil // no newer Update came during the write
	}
	return nil
}

func encode(s Status) ([]byte, error) {
	var err error
	if s.Details, err = Scrub(s.Details); err != nil {
		return nil, err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	if len(data) > MaxSnapshot {
		// Keep the heartbeat: drop the details, say why.
		s.Details, s.State, s.Reason = nil, StateDegraded, fmt.Sprintf("status details over %d bytes", MaxSnapshot)
		return json.Marshal(s)
	}
	return data, nil
}

// Close writes a last snapshot with the state stopped, within ctx.
func (p *Publisher) Close(ctx context.Context) error {
	close(p.quit)
	<-p.done
	p.mu.Lock()
	s := p.last
	if p.next != nil {
		s = *p.next
	}
	p.mu.Unlock()
	s.State, s.Live, s.Ready, s.Updated = StateStopped, false, false, time.Now().UTC()
	data, err := encode(s)
	if err != nil {
		return err
	}
	_, err = p.st.Put(ctx, p.key, data)
	return err
}

// Health is what Main makes of a snapshot.
type Health string

const (
	// HealthUp means the heartbeat is current.
	HealthUp Health = "up"
	// HealthStale means the heartbeat is late; the state can be old.
	HealthStale Health = "stale"
	// HealthOffline means no heartbeat for a long time, or the process
	// stopped.
	HealthOffline Health = "offline"
)

// Entry is one snapshot as Main sees it.
type Entry struct {
	Status
	Health Health        `json:"health"`
	Age    time.Duration `json:"age_ns"`
	// Older is true for a boot of an instance that has a newer boot.
	Older bool `json:"older_boot,omitempty"`
}

// Registry reads the snapshots of one tenant.
type Registry struct {
	st     objstore.Store
	tenant string
	// StaleAfter and OfflineAfter are counted in heartbeat intervals of
	// each instance (defaults 3 and 10).
	StaleAfter, OfflineAfter float64
	// Max limits the snapshots that one Load reads.
	Max int

	mu sync.Mutex
	// seen are the snapshots of the last Load, by key: Load reads a snapshot
	// again only when it changed. Most boots that ended stay for a day.
	seen map[string]seen
}

type seen struct {
	version string
	status  *Status
}

// NewRegistry returns the registry of tenant.
func NewRegistry(st objstore.Store, tenant string) (*Registry, error) {
	if err := objstore.CheckPart("tenant", tenant); err != nil {
		return nil, err
	}
	return &Registry{st: st, tenant: tenant, StaleAfter: 3, OfflineAfter: 10, Max: 10000}, nil
}

// loadParallel is how many snapshots Load reads at the same time.
const loadParallel = 16

// Load reads the snapshots that changed since the last call and judges the
// health of all of them at now. A snapshot
// that cannot be read is left out, with its error in the second result.
func (r *Registry) Load(ctx context.Context, now time.Time) ([]Entry, []error, error) {
	return r.load(ctx, "", now)
}

// LoadRole is Load for the snapshots of one role only.
func (r *Registry) LoadRole(ctx context.Context, role string, now time.Time) ([]Entry, []error, error) {
	return r.load(ctx, role+"/", now)
}

func (r *Registry) load(ctx context.Context, sub string, now time.Time) ([]Entry, []error, error) {
	objs, err := r.st.List(ctx, "status/v1/"+r.tenant+"/"+sub, "", r.Max)
	if err != nil {
		return nil, nil, err
	}
	r.mu.Lock()
	old := r.seen
	r.mu.Unlock()
	entries := make([]*Status, len(objs))
	errs := make([]error, len(objs))
	par.Each(len(objs), loadParallel, func(i int) {
		if s, ok := old[objs[i].Key]; ok && s.version == objs[i].Version() {
			entries[i] = s.status
			return
		}
		entries[i], errs[i] = r.read(ctx, objs[i].Key)
	})
	next := make(map[string]seen, len(objs))
	var out []Entry
	var bad []error
	for i, s := range entries {
		switch {
		case errs[i] != nil && !errors.Is(errs[i], objstore.ErrNotFound):
			bad = append(bad, unreadable(objs[i].Key, errs[i]))
		case s != nil:
			next[objs[i].Key] = seen{objs[i].Version(), s}
			out = append(out, r.judge(*s, now))
		}
	}
	if len(objs) == r.Max {
		bad = append(bad, fmt.Errorf(
			"registry: more than %d process starts in the last day: the other ones do not show", r.Max))
	}
	r.mu.Lock()
	r.seen = next
	r.mu.Unlock()
	markOlder(out)
	return out, bad, nil
}

// UnreadableError is a snapshot that Load could not read: the storage
// failed, or the snapshot is damaged. The process can still run.
type UnreadableError struct {
	Role, Instance, Boot string // from the key
	Err                  error
}

func (e *UnreadableError) Error() string { return e.Err.Error() }

// Unwrap returns the cause.
func (e *UnreadableError) Unwrap() error { return e.Err }

// unreadable names the instance of the snapshot in k (see key).
func unreadable(k string, err error) error {
	p := strings.Split(strings.TrimSuffix(k, ".json"), "/")
	if len(p) != 6 {
		return err
	}
	return &UnreadableError{Role: p[3], Instance: p[4], Boot: p[5], Err: err}
}

func (r *Registry) read(ctx context.Context, k string) (*Status, error) {
	data, _, err := r.st.Get(ctx, k, MaxSnapshot)
	if err != nil {
		return nil, err
	}
	var s Status
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("registry: %s: %w", k, err)
	}
	if err := s.check(); err != nil {
		return nil, fmt.Errorf("registry: %s: %w", k, err)
	}
	if k != key(s.Tenant, s.Role, s.Instance, s.Boot) || s.Tenant != r.tenant {
		// A snapshot must name the key that it is in: a process cannot
		// speak for another one.
		return nil, fmt.Errorf("registry: %s holds the status of %s/%s/%s", k, s.Role, s.Instance, s.Boot)
	}
	return &s, nil
}

// judge is the snapshot s with its health at now.
func (r *Registry) judge(s Status, now time.Time) Entry {
	e := Entry{Status: s, Age: now.Sub(s.Updated)}
	interval := max(s.Interval, time.Second)
	switch {
	case s.State == StateStopped || e.Age > time.Duration(r.OfflineAfter*float64(interval)):
		e.Health = HealthOffline
	case e.Age > time.Duration(r.StaleAfter*float64(interval)):
		e.Health = HealthStale
	default:
		e.Health = HealthUp
	}
	return e
}

// markOlder marks the boots of an instance that has a newer boot, and
// sorts the entries by role, instance and start.
func markOlder(es []Entry) {
	slices.SortFunc(es, func(a, b Entry) int {
		if c := strings.Compare(a.Role+"/"+a.Instance, b.Role+"/"+b.Instance); c != 0 {
			return c
		}
		return b.Started.Compare(a.Started)
	})
	for i := 1; i < len(es); i++ {
		if es[i].Role == es[i-1].Role && es[i].Instance == es[i-1].Instance {
			es[i].Older = true
		}
	}
}

// Prune removes the snapshots that are offline and older than
// forgetAfter. Only Main prunes; it is the one process that may remove
// the keys of other processes (see the storage permissions in the docs).
func (r *Registry) Prune(ctx context.Context, es []Entry, forgetAfter time.Duration) (int, error) {
	n := 0
	for _, e := range es {
		if e.Health != HealthOffline || e.Age < forgetAfter {
			continue
		}
		if err := r.st.Delete(ctx, key(e.Tenant, e.Role, e.Instance, e.Boot)); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

package cluster

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

// The desired settings of the ingestors (docs/cluster.md#settings-from-main).
// Main writes them; each ingestor reads the cluster-wide defaults and its
// own overrides, applies them all or nothing, and tells the versions that
// it applied in its status.
const (
	// desiredMaxBytes is the largest settings document.
	desiredMaxBytes = 1 << 20
	// ChangeKeep is how long Main keeps the audit of the changes.
	ChangeKeep = 30 * 24 * time.Hour
	// changePage is the page of the change listing.
	changePage = 1000
)

// ErrStale is a write that was not based on the stored version: read
// again, then write.
var ErrStale = errors.New("the settings changed since they were read: read them again")

// Desired is one version of the settings of a scope.
type Desired struct {
	Version uint64 `json:"version"`
	Scope   string `json:"scope"`
	// Instance is the ingestor of an instance override.
	Instance string                 `json:"instance,omitempty"`
	Actor    string                 `json:"actor,omitempty"`
	Updated  time.Time              `json:"updated,omitzero"`
	Settings config.DesiredSettings `json:"settings"`
}

// Change is the audit of one change: who, when, which version and which
// fields, for which ingestors. It has no values: settings can be
// sensitive.
type Change struct {
	ID       string    `json:"id"`
	Scope    string    `json:"scope"`
	Instance string    `json:"instance,omitempty"`
	Version  uint64    `json:"version"`
	Actor    string    `json:"actor"`
	Time     time.Time `json:"time"`
	Fields   []string  `json:"fields"`
	Affected []string  `json:"affected"`
	// Preflight is the candidate that was checked before the publish;
	// Forced is a publish anyway, with the instances that did not say ok.
	Preflight string   `json:"preflight,omitempty"`
	Forced    bool     `json:"forced,omitempty"`
	Failing   []string `json:"failing,omitempty"`
}

// Note is who made a change and how it was checked, for the audit.
type Note struct {
	Actor     string
	Affected  []string
	Preflight string
	Forced    bool
	Failing   []string
}

// DesiredStore keeps the desired settings of one role (the ingestors or
// the analyzers) in the shared storage. The two roles share the audit of
// the changes.
type DesiredStore struct {
	st     objstore.Store
	tenant string
	role   string
}

// NewDesiredStore opens the desired settings of a role (ingestor or
// analyzer) of tenant.
func NewDesiredStore(st objstore.Store, tenant, role string) (*DesiredStore, error) {
	if err := objstore.CheckPart("tenant", tenant); err != nil {
		return nil, err
	}
	if role != registry.RoleIngestor && role != registry.RoleAnalyzer {
		return nil, fmt.Errorf("desired settings: no settings for the %q role", role)
	}
	return &DesiredStore{st: st, tenant: tenant, role: role}, nil
}

// Role is the role whose settings the store keeps.
func (d *DesiredStore) Role() string { return d.role }

func (d *DesiredStore) prefix() string { return "desired/v1/" + d.tenant + "/" }

// key is cluster.json and ingestor/<id>.json for the ingestors,
// analyzer-cluster.json and analyzer/<id>.json for the analyzers.
func (d *DesiredStore) key(instance string) string {
	if instance != "" {
		return d.prefix() + d.role + "/" + instance + ".json"
	}
	if d.role == registry.RoleAnalyzer {
		return d.prefix() + "analyzer-cluster.json"
	}
	return d.prefix() + "cluster.json"
}

// Read returns the settings of the cluster (instance "") or of one
// ingestor, and the ETag. No settings are version 0.
func (d *DesiredStore) Read(ctx context.Context, instance string) (Desired, string, error) {
	scope := d.scopeOf(instance)
	if instance != "" {
		if err := objstore.CheckPart("instance", instance); err != nil {
			return Desired{}, "", err
		}
	}
	b, obj, err := d.st.Get(ctx, d.key(instance), desiredMaxBytes)
	if errors.Is(err, objstore.ErrNotFound) {
		return Desired{Scope: scope, Instance: instance}, "", nil
	}
	if err != nil {
		return Desired{}, "", err
	}
	var out Desired
	if err := json.Unmarshal(b, &out); err != nil {
		return Desired{}, "", fmt.Errorf("desired settings %s: %w", d.key(instance), err)
	}
	return out, obj.ETag, nil
}

// Overrides lists the ingestors that have overrides.
func (d *DesiredStore) Overrides(ctx context.Context) ([]string, error) {
	var out []string
	after := ""
	for {
		objs, err := d.st.List(ctx, d.prefix()+d.role+"/", after, changePage)
		if err != nil {
			return nil, err
		}
		for _, o := range objs {
			name := strings.TrimSuffix(strings.TrimPrefix(o.Key, d.prefix()+d.role+"/"), ".json")
			out = append(out, name)
		}
		if len(objs) < changePage {
			return out, nil
		}
		after = objs[len(objs)-1].Key
	}
}

func (d *DesiredStore) scopeOf(instance string) string {
	cs, is := config.ScopesOf(d.role)
	if instance == "" {
		return cs
	}
	return is
}

// Write publishes s as the next version of the cluster (instance "") or
// of one ingestor. base must be the stored version (ErrStale), so two
// writers never lose a change. It keeps the audit of the change, with the
// affected ingestors.
func (d *DesiredStore) Write(ctx context.Context, instance string, base uint64, s config.DesiredSettings,
	actor string, affected []string, now time.Time,
) (Desired, error) {
	return d.WriteNoted(ctx, instance, base, s, Note{Actor: actor, Affected: affected}, now)
}

// WriteNoted is Write with the preflight of the change in its audit.
func (d *DesiredStore) WriteNoted(ctx context.Context, instance string, base uint64, s config.DesiredSettings,
	note Note, now time.Time,
) (Desired, error) {
	actor := note.Actor
	if err := s.Check(d.scopeOf(instance)); err != nil {
		return Desired{}, err
	}
	cur, etag, err := d.Read(ctx, instance)
	if err != nil {
		return Desired{}, err
	}
	if cur.Version != base {
		return Desired{}, ErrStale
	}
	next := Desired{
		Version: base + 1, Scope: d.scopeOf(instance), Instance: instance, Actor: actor, Updated: now.UTC(), Settings: s,
	}
	b, err := json.Marshal(next)
	if err != nil {
		return Desired{}, err
	}
	if etag == "" {
		_, err = d.st.Create(ctx, d.key(instance), b)
	} else {
		_, err = d.st.Replace(ctx, d.key(instance), b, etag)
	}
	if errors.Is(err, objstore.ErrExists) || errors.Is(err, objstore.ErrConflict) {
		return Desired{}, ErrStale
	}
	if err != nil {
		return Desired{}, err
	}
	ch := Change{
		Scope: next.Scope, Instance: instance, Version: next.Version, Actor: actor, Time: next.Updated,
		Fields: fieldsOf(cur.Settings, s), Affected: note.Affected,
		Preflight: note.Preflight, Forced: note.Forced, Failing: note.Failing,
	}
	if err := d.audit(ctx, ch); err != nil {
		slog.WarnContext(ctx, "desired settings: audit", "err", err)
	}
	slog.InfoContext(ctx, "desired settings published", "scope", next.Scope, "instance", instance,
		"version", next.Version, "actor", actor, "fields", ch.Fields, "forced", note.Forced)
	return next, nil
}

// fieldsOf names the fields that differ between a and b.
func fieldsOf(a, b config.DesiredSettings) []string {
	ja, jb := fieldMap(a), fieldMap(b)
	var out []string
	for k, v := range jb {
		if ja[k] != v {
			out = append(out, k)
		}
	}
	for k := range ja {
		if _, ok := jb[k]; !ok {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// fieldMap is the JSON of each field of s, the receivers and
// destinations by name ("destinations.<name>").
func fieldMap(s config.DesiredSettings) map[string]string {
	out := map[string]string{}
	put := func(k string, v any) {
		if b, err := json.Marshal(v); err == nil {
			out[k] = string(b)
		}
	}
	if s.ResponseMode != nil {
		put("response_mode", s.ResponseMode)
	}
	if s.Processors != nil {
		put("processors", s.Processors)
	}
	if s.Sampling != nil {
		put("sampling", s.Sampling)
	}
	if s.SelfMetrics != nil {
		put("self_metrics", s.SelfMetrics)
	}
	for k, v := range s.Receivers {
		put("receivers."+k, v)
	}
	for k, v := range s.Destinations {
		put("destinations."+k, v)
	}
	if s.Limits != nil {
		put("limits", s.Limits)
	}
	if s.Duplicates != nil {
		put("duplicates", s.Duplicates)
	}
	if s.ClockSkew != nil {
		put("clock_skew", s.ClockSkew)
	}
	return out
}

// audit writes the change. Its key sorts the newest first.
func (d *DesiredStore) audit(ctx context.Context, ch Change) error {
	var r [4]byte
	_, _ = rand.Read(r[:])
	ch.ID = fmt.Sprintf("%019d-%s", math.MaxInt64-ch.Time.UnixNano(), hex.EncodeToString(r[:]))
	b, err := json.Marshal(ch)
	if err != nil {
		return err
	}
	_, err = d.st.Create(ctx, d.prefix()+"changes/"+ch.ID+".json", b)
	return err
}

// Changes are the newest changes, at most limit. It removes the changes
// older than ChangeKeep.
func (d *DesiredStore) Changes(ctx context.Context, limit int, now time.Time) ([]Change, error) {
	var out []Change
	after := ""
	for {
		objs, err := d.st.List(ctx, d.prefix()+"changes/", after, changePage)
		if err != nil {
			return out, err
		}
		for _, o := range objs {
			if t := changeTime(o.Key); !t.IsZero() && now.Sub(t) > ChangeKeep {
				_ = d.st.Delete(ctx, o.Key)
				continue
			}
			if len(out) >= limit {
				continue
			}
			b, _, err := d.st.Get(ctx, o.Key, desiredMaxBytes)
			if err != nil {
				continue // removed in the meantime
			}
			var ch Change
			if json.Unmarshal(b, &ch) == nil {
				out = append(out, ch)
			}
		}
		if len(objs) < changePage {
			return out, nil
		}
		after = objs[len(objs)-1].Key
	}
}

// changeTime is the time in the key of a change.
func changeTime(key string) time.Time {
	base := key[strings.LastIndexByte(key, '/')+1:]
	n, err := strconv.ParseInt(strings.SplitN(base, "-", 2)[0], 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(0, math.MaxInt64-n)
}

// DesiredState is what an ingestor applied: the versions of the cluster
// settings and of its overrides (0: none, the deployment config only),
// and the last rejection.
type DesiredState struct {
	Cluster  uint64     `json:"cluster_version"`
	Instance uint64     `json:"instance_version"`
	Rejected *Rejection `json:"rejected,omitempty"`
}

// Rejection is a pair of versions that the ingestor did not apply, and why.
// The previous settings stay active.
type Rejection struct {
	Cluster  uint64    `json:"cluster_version"`
	Instance uint64    `json:"instance_version"`
	Error    string    `json:"error"`
	Time     time.Time `json:"time"`
}

// ApplyFunc applies the settings all or nothing: on an error, the
// previous settings stay active.
type ApplyFunc func(cluster, instance config.DesiredSettings) error

// Applier applies the desired settings in an ingestor.
type Applier struct {
	Store    *DesiredStore
	Instance string
	Apply    ApplyFunc

	mu    sync.Mutex
	state DesiredState
	again bool
}

// State is what the ingestor applied.
func (a *Applier) State() DesiredState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state
}

// Again makes the next Step apply the settings also when their versions
// did not change: after a reload of the deployment config.
func (a *Applier) Again() {
	a.mu.Lock()
	a.again = true
	a.mu.Unlock()
}

// Step reads the settings and applies a newer version. It never applies
// an older version than it applied, and it tries a rejected pair of
// versions only one time.
func (a *Applier) Step(ctx context.Context, now time.Time) error {
	c, _, err := a.Store.Read(ctx, "")
	if err != nil {
		return err
	}
	in, _, err := a.Store.Read(ctx, a.Instance)
	if err != nil {
		return err
	}
	a.mu.Lock()
	st, again := a.state, a.again
	a.mu.Unlock()
	if c.Version < st.Cluster || in.Version < st.Instance {
		return fmt.Errorf("desired settings: the stored versions (%d, %d) are older than the applied (%d, %d)",
			c.Version, in.Version, st.Cluster, st.Instance)
	}
	same := c.Version == st.Cluster && in.Version == st.Instance
	rejected := st.Rejected != nil && st.Rejected.Cluster == c.Version && st.Rejected.Instance == in.Version
	if (same && !again) || (rejected && !again) {
		return nil
	}
	err = a.Apply(c.Settings, in.Settings)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.again = false
	if err != nil {
		a.state.Rejected = &Rejection{Cluster: c.Version, Instance: in.Version, Error: capText(err.Error()), Time: now}
		slog.WarnContext(ctx, "desired settings rejected; the previous settings stay", "cluster_version", c.Version,
			"instance_version", in.Version, "err", err)
		return nil
	}
	a.state = DesiredState{Cluster: c.Version, Instance: in.Version}
	slog.InfoContext(ctx, "desired settings applied", "cluster_version", c.Version, "instance_version", in.Version)
	return nil
}

// capText cuts an error to the size of a status field.
func capText(s string) string {
	const maxLen = 300
	if len(s) > maxLen {
		return s[:maxLen] + "…"
	}
	return s
}

// The convergence of one ingestor, as Main shows it.
const (
	ConvApplied  = "applied"
	ConvPending  = "pending"
	ConvRejected = "rejected"
	ConvOffline  = "offline"
)

// Convergence is the state of the settings of one ingestor.
type Convergence struct {
	Instance string `json:"instance"`
	Health   string `json:"health"`
	State    string `json:"state"`
	// Want are the versions that Main published; Applied the versions
	// that the ingestor applied.
	WantCluster  uint64        `json:"want_cluster_version"`
	WantInstance uint64        `json:"want_instance_version"`
	Applied      *DesiredState `json:"applied,omitempty"`
	Error        string        `json:"error,omitempty"`
}

// Converge tells the state of each running instance of role (the newest
// boot of each): ingestor or analyzer. overrides are the override
// versions by instance.
func Converge(snap *Snapshot, role string, cluster uint64, overrides map[string]uint64) []Convergence {
	out := []Convergence{}
	for _, in := range snap.Instances {
		if in.Role != role || in.Older {
			continue
		}
		c := Convergence{
			Instance: in.Instance, Health: string(in.Health), WantCluster: cluster, WantInstance: overrides[in.Instance],
		}
		c.Applied = appliedOf(in.Details)

		c.State, c.Error = convergence(in.Health == registry.HealthOffline || in.State == registry.StateStopped, c)
		out = append(out, c)
	}
	return out
}

// appliedOf is the desired state in the details of an ingestor or an
// analyzer.
func appliedOf(d *Details) *DesiredState {
	switch {
	case d == nil:
		return nil
	case d.Ingestor != nil:
		return d.Ingestor.Desired
	case d.Analyzer != nil:
		return d.Analyzer.Desired
	}
	return nil
}

func convergence(offline bool, c Convergence) (state, reason string) {
	if offline {
		return ConvOffline, ""
	}
	a := c.Applied
	if a == nil {
		return ConvPending, "the instance reports no settings version"
	}
	if r := a.Rejected; r != nil && r.Cluster == c.WantCluster && r.Instance == c.WantInstance {
		return ConvRejected, r.Error
	}
	if a.Cluster == c.WantCluster && a.Instance == c.WantInstance {
		return ConvApplied, ""
	}
	return ConvPending, ""
}

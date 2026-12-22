package cluster

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/opstat"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

// The desired settings of the ingestors (docs/cluster.md#settings-from-main).
// Main writes them; each ingestor reads the cluster-wide defaults and its
// own overrides, applies them all or nothing, and tells the versions that
// it applied in its status.
const (
	// desiredMaxBytes is the largest settings document.
	desiredMaxBytes = 1 << 20
	// desiredPage is the page of the listings.
	desiredPage = 1000
	// recoverTimeout limits the reads and writes that finish a publish
	// after its write, also when the caller went away.
	recoverTimeout = 15 * time.Second
)

// ErrStale is a write that was not based on the stored version: read
// again, then write.
var ErrStale = errors.New("the settings changed since they were read: read them again")

// errSettings are stored settings that this version cannot read as they
// are: a field of a newer version, or a value of the wrong type. To
// ignore the field would apply other settings than the published ones.
var errSettings = errors.New("this version cannot read the settings")

// Desired is one version of the settings of a scope.
type Desired struct {
	Version uint64 `json:"version"`
	Scope   string `json:"scope"`
	// Instance is the ingestor of an instance override.
	Instance string                 `json:"instance,omitempty"`
	Actor    string                 `json:"actor,omitempty"`
	Updated  time.Time              `json:"updated,omitzero"`
	Settings config.DesiredSettings `json:"settings"`
	// Revision identifies the bundle with these settings: for the
	// cluster-wide settings the one of an instance without overrides, for
	// overrides the one of the instance.
	Revision string `json:"revision,omitempty"`

	raw json.RawMessage // the stored text of Settings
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

// record is the stored document of a scope: the settings with the audit
// of the change that made them. One write stores both, thus no published
// version is without its audit (changes.go).
type record struct {
	Desired
	Settings json.RawMessage `json:"settings"`
	Change   *Change         `json:"change,omitempty"`
}

// Read returns the settings of the cluster (instance "") or of one
// ingestor, and the ETag. No settings are version 0. Settings that this
// version does not know are an error; the version is then still set. The
// revision of overrides needs the cluster-wide settings too (Revision).
func (d *DesiredStore) Read(ctx context.Context, instance string) (Desired, string, error) {
	out, _, etag, err := d.load(ctx, instance)
	return out, etag, err
}

func (d *DesiredStore) load(ctx context.Context, instance string) (Desired, *Change, string, error) {
	if instance != "" {
		if err := objstore.CheckPart("instance", instance); err != nil {
			return Desired{}, nil, "", err
		}
	}
	key := d.key(instance)
	b, obj, err := d.st.Get(ctx, key, desiredMaxBytes)
	if errors.Is(err, objstore.ErrNotFound) {
		return Desired{Scope: d.scopeOf(instance), Instance: instance, Revision: RevisionNone}, nil, "", nil
	}
	if err != nil {
		return Desired{}, nil, "", err
	}
	var r record
	if err := json.Unmarshal(b, &r); err != nil {
		return Desired{}, nil, "", fmt.Errorf("desired settings %s: %w", key, err)
	}
	out := r.Desired
	out.raw, out.Revision = r.Settings, ""
	if instance == "" {
		out.Revision = Revision(out, Desired{})
	}
	if len(r.Settings) == 0 {
		return out, r.Change, obj.ETag, nil
	}
	dec := json.NewDecoder(bytes.NewReader(r.Settings))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out.Settings); err != nil {
		return out, r.Change, obj.ETag, fmt.Errorf("desired settings %s: %w: %w", key, errSettings, err)
	}
	return out, r.Change, obj.ETag, nil
}

// Overrides lists the ingestors that have overrides.
func (d *DesiredStore) Overrides(ctx context.Context) ([]string, error) {
	var out []string
	after := ""
	for {
		objs, err := d.st.List(ctx, d.prefix()+d.role+"/", after, desiredPage)
		if err != nil {
			return nil, err
		}
		for _, o := range objs {
			name := strings.TrimSuffix(strings.TrimPrefix(o.Key, d.prefix()+d.role+"/"), ".json")
			out = append(out, name)
		}
		if len(objs) < desiredPage {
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
//
// The write of the new version also stores its audit. Then it writes the
// audit record of the change; when that fails, the next publish of the
// scope or the next read of the changes writes it (changes.go).
func (d *DesiredStore) WriteNoted(ctx context.Context, instance string, base uint64, s config.DesiredSettings,
	note Note, now time.Time,
) (Desired, error) {
	start := time.Now()
	out, err := d.writeNoted(ctx, instance, base, s, note, now)
	opstat.Publishes.Observe(time.Since(start), d.role, opstat.Result(err))
	return out, err
}

func (d *DesiredStore) writeNoted(ctx context.Context, instance string, base uint64, s config.DesiredSettings,
	note Note, now time.Time,
) (Desired, error) {
	if err := s.Check(d.scopeOf(instance)); err != nil {
		return Desired{}, err
	}
	cur, last, etag, err := d.load(ctx, instance)
	if err != nil {
		return Desired{}, err
	}
	if cur.Version != base {
		return Desired{}, ErrStale
	}
	// The new version replaces the audit of the current version in the
	// document: its record must be there first.
	if err := d.ensureAudit(ctx, last, now); err != nil {
		return Desired{}, fmt.Errorf("nothing is published: write the audit record of version %d: %w", base, err)
	}
	next := Desired{
		Version: base + 1, Scope: d.scopeOf(instance), Instance: instance, Actor: note.Actor, Updated: now.UTC(),
		Settings: s,
	}
	if err := d.seal(ctx, &next); err != nil {
		return Desired{}, fmt.Errorf("nothing is published: %w", err)
	}
	ch := newChange(next, note, ChangedFields(cur.Settings, s))
	if err := d.publish(ctx, next, ch, etag); err != nil {
		return Desired{}, err
	}
	// The version is published: finish the audit also when the caller went
	// away.
	actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recoverTimeout)
	defer cancel()
	if err := d.ensureAudit(actx, ch, now); err != nil {
		slog.WarnContext(ctx, "desired settings: the audit record waits in the settings document; it is written later",
			"change", ch.ID, "err", err)
	}
	slog.InfoContext(ctx, "desired settings published", "scope", next.Scope, "instance", instance,
		"version", next.Version, "revision", next.Revision, "actor", next.Actor, "fields", ch.Fields, "forced", ch.Forced)
	return next, nil
}

// seal sets the stored text and the revision of next.
func (d *DesiredStore) seal(ctx context.Context, next *Desired) error {
	raw, err := json.Marshal(next.Settings)
	if err != nil {
		return err
	}
	next.raw = raw
	if next.Instance == "" {
		next.Revision = Revision(*next, Desired{})
		return nil
	}
	c, _, err := d.Read(ctx, "")
	if err != nil && !errors.Is(err, errSettings) {
		return fmt.Errorf("read the cluster-wide settings: %w", err)
	}
	next.Revision = Revision(c, *next)
	return nil
}

// publish writes the document of next over the version with etag (""
// for none). An error of the write does not tell whether the storage did
// it (a lost answer), thus publish then looks for its own change.
func (d *DesiredStore) publish(ctx context.Context, next Desired, ch *Change, etag string) error {
	b, err := json.Marshal(record{Desired: next, Settings: next.raw, Change: ch})
	if err != nil {
		return err
	}
	if etag == "" {
		_, err = d.st.Create(ctx, d.key(next.Instance), b)
	} else {
		_, err = d.st.Replace(ctx, d.key(next.Instance), b, etag)
	}
	if err == nil {
		return nil
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recoverTimeout)
	defer cancel()
	stored, rerr := d.published(rctx, next.Instance, ch)
	switch {
	case rerr != nil:
		return fmt.Errorf("it is not known whether version %d is published; read the settings again: %w",
			next.Version, errors.Join(err, rerr))
	case stored:
		return nil
	case errors.Is(err, objstore.ErrExists), errors.Is(err, objstore.ErrConflict):
		return ErrStale
	}
	return fmt.Errorf("version %d is not published; read the settings again before you try again: %w", next.Version, err)
}

// published tells whether the change ch was published: it is in the
// document, or a later version replaced it and has thus written its
// audit record.
func (d *DesiredStore) published(ctx context.Context, instance string, ch *Change) (bool, error) {
	cur, last, _, err := d.load(ctx, instance)
	if err != nil && !errors.Is(err, errSettings) {
		return false, err
	}
	if last != nil && last.ID == ch.ID {
		return true, nil
	}
	if cur.Version <= ch.Version {
		return false, nil
	}
	_, err = d.st.Head(ctx, d.changeKey(ch.ID))
	if errors.Is(err, objstore.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// DesiredState is what an ingestor applied: the revision of its bundle
// (RevisionNone: the deployment config only; empty from a release that
// does not tell it), the versions of the cluster settings and of its
// overrides, and the last rejection.
type DesiredState struct {
	Revision string     `json:"revision,omitempty"`
	Cluster  uint64     `json:"cluster_version"`
	Instance uint64     `json:"instance_version"`
	Rejected *Rejection `json:"rejected,omitempty"`
}

// Rejection is a bundle that the ingestor did not apply, and why. The
// previous settings stay active.
type Rejection struct {
	Revision string    `json:"revision,omitempty"`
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
	st := a.state
	st.Revision = cmp.Or(st.Revision, RevisionNone)
	return st
}

// Again makes the next Step apply the settings also when their versions
// did not change: after a reload of the deployment config.
func (a *Applier) Again() {
	a.mu.Lock()
	a.again = true
	a.mu.Unlock()
}

// takeAgain returns again and clears it, before the apply: an Again
// during the apply counts for the next step.
func (a *Applier) takeAgain() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	again := a.again
	a.again = false
	return again
}

// Step reads the settings and applies them when their revision is not the
// applied one. It never applies an older version than it applied, and it
// tries a rejected pair of versions only one time.
func (a *Applier) Step(ctx context.Context, now time.Time) error {
	c, _, cerr := a.Store.Read(ctx, "")
	in, _, ierr := a.Store.Read(ctx, a.Instance)
	for _, err := range []error{cerr, ierr} {
		if err != nil && !errors.Is(err, errSettings) {
			return err
		}
	}
	st := a.State()
	if c.Version < st.Cluster || in.Version < st.Instance {
		return fmt.Errorf("desired settings: the stored versions (%d, %d) are older than the applied (%d, %d)",
			c.Version, in.Version, st.Cluster, st.Instance)
	}
	again := a.takeAgain()
	next := DesiredState{Revision: Revision(c, in), Cluster: c.Version, Instance: in.Version}
	if !again {
		if r := st.Rejected; r != nil && r.Revision == next.Revision && r.Cluster == c.Version && r.Instance == in.Version {
			return nil
		}
		if st.Revision == next.Revision { // the same settings: no apply
			a.mu.Lock()
			a.state = next
			a.mu.Unlock()
			return nil
		}
	}
	err := errors.Join(cerr, ierr) // settings of a newer version
	if err == nil {
		err = a.Apply(c.Settings, in.Settings)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err != nil {
		a.state.Rejected = &Rejection{
			Revision: next.Revision, Cluster: c.Version, Instance: in.Version, Error: capText(err.Error()), Time: now,
		}
		slog.WarnContext(ctx, "desired settings rejected; the previous settings stay", "revision", next.Revision,
			"cluster_version", c.Version,
			"instance_version", in.Version, "err", err)
		return nil
	}
	a.state = next
	slog.InfoContext(ctx, "desired settings applied", "revision", next.Revision,
		"cluster_version", c.Version, "instance_version", in.Version)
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
	ConvDisabled = "disabled" // shared_storage.disable_settings
)

// Convergence is the state of the settings of one ingestor.
type Convergence struct {
	Instance string `json:"instance"`
	Health   string `json:"health"`
	State    string `json:"state"`
	// Want are the revision and the versions that Main published; Applied
	// the ones that the ingestor applied.
	WantRevision string        `json:"want_revision"`
	WantCluster  uint64        `json:"want_cluster_version"`
	WantInstance uint64        `json:"want_instance_version"`
	Applied      *DesiredState `json:"applied,omitempty"`
	Error        string        `json:"error,omitempty"`
}

// Converge tells the state of each running instance of role (the newest
// boot of each): ingestor or analyzer. overrides are the overrides by
// instance.
func Converge(snap *Snapshot, role string, cluster Desired, overrides map[string]Desired) []Convergence {
	out := []Convergence{}
	for _, in := range snap.Instances {
		if in.Role != role || in.Older {
			continue
		}
		c := Convergence{
			Instance: in.Instance, Health: string(in.Health), WantRevision: Revision(cluster, overrides[in.Instance]),
			WantCluster: cluster.Version, WantInstance: overrides[in.Instance].Version,
		}
		c.Applied = appliedOf(in.Details)
		c.State, c.Error = convergence(in.Health == registry.HealthOffline || in.State == registry.StateStopped, c)
		if c.State != ConvOffline && settingsDisabled(in.Details) {
			c.State, c.Error = ConvDisabled, ""
		}
		out = append(out, c)
	}
	return out
}

// settingsDisabled tells whether an instance uses only its config file.
func settingsDisabled(d *Details) bool {
	return d != nil && ((d.Ingestor != nil && d.Ingestor.SettingsDisabled) ||
		(d.Analyzer != nil && d.Analyzer.SettingsDisabled))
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
	if r := a.Rejected; r != nil && c.wants(r.Revision, r.Cluster, r.Instance) {
		return ConvRejected, r.Error
	}
	if c.wants(a.Revision, a.Cluster, a.Instance) {
		return ConvApplied, ""
	}
	return ConvPending, ""
}

// wants tells whether a bundle is the published one. An instance of a
// release before the revisions tells only the versions.
func (c Convergence) wants(revision string, cluster, instance uint64) bool {
	if revision == "" {
		return cluster == c.WantCluster && instance == c.WantInstance
	}
	return revision == c.WantRevision
}

package api

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/par"
	"github.com/eenchev/otel-swissknife/internal/registry"
	"github.com/eenchev/otel-swissknife/internal/transform"
)

// desiredBody is a change of the desired settings: the version that it
// changes and the new settings.
type desiredBody struct {
	Version  uint64                 `json:"version"`
	Settings config.DesiredSettings `json:"settings"`
	// Force publishes without the preflight (cluster-wide only), after
	// the failed Preflight, for the audit.
	Force     bool   `json:"force,omitempty"`
	Preflight string `json:"preflight,omitempty"`
}

// desiredView is the desired settings of the cluster and the state of
// each instance of the role: the ingestors or the analyzers.
type desiredView struct {
	Role    string          `json:"role"`
	Cluster cluster.Desired `json:"cluster"`
	// Overrides are the override versions by instance.
	Overrides map[string]uint64     `json:"overrides"`
	Instances []cluster.Convergence `json:"instances"`
	// Editor and TrafficEditor tell what the signed-in user can change.
	Editor        bool `json:"editor"`
	TrafficEditor bool `json:"traffic_editor"`
}

var errNoSettings = httpError{http.StatusNotFound, "the desired settings are only in the main role"}

// settingsSet is the desired settings of one role: the ingestors or the
// analyzers. Its stores are nil when Main has no settings.
type settingsSet struct {
	role string
	d    *cluster.DesiredStore
	pf   *cluster.PreflightStore
}

func (s *Server) ingestorSettings() settingsSet {
	return settingsSet{registry.RoleIngestor, s.Desired, s.Preflight}
}

func (s *Server) analyzerSettings() settingsSet {
	return settingsSet{registry.RoleAnalyzer, s.AnalyzerDesired, s.AnalyzerPreflight}
}

// settingsRoutes are the desired settings of the ingestors and of the
// analyzers (Main only).
func (s *Server) settingsRoutes(h route) {
	ing, an := s.ingestorSettings, s.analyzerSettings
	h("GET /api/v1/cluster/settings", do("Get the cluster-wide desired settings of the ingestors and the state "+
		"of each ingestor: applied, pending, rejected, disabled or offline (Main only)", s.desiredSettings(ing)))
	h("PUT /api/v1/cluster/settings", withBody[desiredBody](do("Publish a new version of the cluster-wide "+
		"settings: response mode, processors, sampling, self-metric groups (Main only)", s.putSettings(ing))))
	h("GET /api/v1/cluster/settings/changes", do("List the changes of the desired settings of the ingestors "+
		"and analyzers, newest first: who, when, version, fields and instances; no values (Main only)",
		s.settingsChanges).withQuery("limit"))
	h("GET /api/v1/cluster/settings/{instance}", do("Get the overrides of one ingestor (Main only)",
		s.instanceSettings(ing)))
	h("PUT /api/v1/cluster/settings/{instance}", withBody[desiredBody](do("Publish a new version of the "+
		"overrides of one ingestor: receivers, destinations, faults, added black holes (Main only)",
		s.putInstanceSettings(ing))))
	h("GET /api/v1/cluster/analyzer-settings", do("Get the cluster-wide detector settings of the analyzers and "+
		"the state of each analyzer: applied, pending, rejected, disabled or offline (Main only)", s.desiredSettings(an)))
	h("PUT /api/v1/cluster/analyzer-settings", withBody[desiredBody](do("Publish a new version of the "+
		"cluster-wide detector settings: limits, duplicates, clock skew (Main only)", s.putSettings(an))))
	h("GET /api/v1/cluster/analyzer-settings/{instance}", do("Get the overrides of one analyzer (Main only)",
		s.instanceSettings(an)))
	h("PUT /api/v1/cluster/analyzer-settings/{instance}", withBody[desiredBody](do("Publish a new version of "+
		"the detector settings of one analyzer (Main only)", s.putInstanceSettings(an))))
}

func (s *Server) desiredSettings(of func() settingsSet) func(*http.Request) (desiredView, error) {
	return func(r *http.Request) (desiredView, error) {
		return s.desiredView(r, of())
	}
}

// overrideReads is the most overrides read at the same time.
const overrideReads = 32

func (s *Server) desiredView(r *http.Request, set settingsSet) (desiredView, error) {
	if set.d == nil {
		return desiredView{}, errNoSettings
	}
	snap, err := s.snapshot(r.Context())
	if err != nil {
		return desiredView{}, err
	}
	ctx := r.Context()
	c, _, err := set.d.Read(ctx, "")
	if err != nil {
		return desiredView{}, err
	}
	ids, err := set.d.Overrides(ctx)
	if err != nil {
		return desiredView{}, err
	}
	out := desiredView{Role: set.role, Cluster: c, Overrides: map[string]uint64{}}
	own := map[string]cluster.Desired{}
	ds, errs := make([]cluster.Desired, len(ids)), make([]error, len(ids))
	par.Each(len(ids), overrideReads, func(i int) { ds[i], _, errs[i] = set.d.Read(ctx, ids[i]) })
	if err := errors.Join(errs...); err != nil {
		return desiredView{}, err
	}
	for i, id := range ids {
		out.Overrides[id], own[id] = ds[i].Version, ds[i]
	}
	out.Instances = cluster.Converge(snap, set.role, c, own)
	a := cluster.SignedIn(ctx)
	out.TrafficEditor = slices.Contains(s.clusterConfig().Settings.TrafficEditors, a)
	out.Editor = out.TrafficEditor || slices.Contains(s.clusterConfig().Settings.Editors, a)
	return out, nil
}

// clusterConfig is the cluster section of the config; empty without one.
func (s *Server) clusterConfig() config.Cluster {
	if s.Config == nil {
		return config.Cluster{}
	}
	return s.Config.Cluster
}

func (s *Server) sharedStorage() config.SharedStorage {
	if s.Config == nil || s.Config.SharedStorage == nil {
		return config.SharedStorage{}
	}
	return *s.Config.SharedStorage
}

func (*Server) instanceSettings(of func() settingsSet) func(*http.Request) (cluster.Desired, error) {
	return func(r *http.Request) (cluster.Desired, error) {
		set := of()
		if set.d == nil {
			return cluster.Desired{}, errNoSettings
		}
		d, _, err := set.d.Read(r.Context(), r.PathValue("instance"))
		if err != nil {
			return cluster.Desired{}, badRequest(err)
		}
		c, _, err := set.d.Read(r.Context(), "")
		if err != nil {
			return cluster.Desired{}, err
		}
		d.Revision = cluster.Revision(c, d)
		return d, nil
	}
}

func (s *Server) settingsChanges(r *http.Request) ([]cluster.Change, error) {
	if s.Desired == nil {
		return nil, errNoSettings
	}
	out, err := s.Desired.Changes(r.Context(), min(max(intParam(r, "limit", 100), 1), 1000), time.Now())
	if out == nil {
		out = []cluster.Change{}
	}
	return out, err
}

// mayChange refuses a user that is not a settings editor, and a change
// that can stop traffic from a user that is not a traffic editor.
func (s *Server) mayChange(r *http.Request, set config.DesiredSettings) error {
	if set.Disruptive() {
		return s.trafficEditor(r)
	}
	a, cs := cluster.SignedIn(r.Context()), s.clusterConfig().Settings
	if !slices.Contains(cs.Editors, a) && !slices.Contains(cs.TrafficEditors, a) {
		return httpError{http.StatusForbidden, a + " is not in cluster.settings.editors"}
	}
	return nil
}

// trafficEditor refuses a user that is not a traffic editor.
func (s *Server) trafficEditor(r *http.Request) error {
	if a := cluster.SignedIn(r.Context()); !slices.Contains(s.clusterConfig().Settings.TrafficEditors, a) {
		return httpError{http.StatusForbidden, a + " is not in cluster.settings.traffic_editors: only they can " +
			"change receivers, switch destinations, change what they get, inject faults and reload a process"}
	}
	return nil
}

func (s *Server) putSettings(of func() settingsSet) func(*http.Request) (cluster.Desired, error) {
	return func(r *http.Request) (cluster.Desired, error) {
		set := of()
		if set.d == nil {
			return cluster.Desired{}, errNoSettings
		}
		var b desiredBody
		if err := decode(r, &b); err != nil {
			return cluster.Desired{}, err
		}
		return s.publishClusterBody(r, set, b)
	}
}

// publishClusterBody checks and publishes a version of the cluster-wide
// settings of a role.
func (s *Server) publishClusterBody(r *http.Request, set settingsSet, b desiredBody) (cluster.Desired, error) {
	if err := s.mayChange(r, b.Settings); err != nil {
		return cluster.Desired{}, err
	}
	// Main checks the settings on the default config: the scope, the
	// processors compile, and the other fields are valid.
	if err := checkOnDefault(set.role, b.Settings, config.DesiredSettings{}); err != nil {
		return cluster.Desired{}, err
	}
	if err := s.unmanaged(r.Context(), set, "", b.Settings); err != nil {
		return cluster.Desired{}, err
	}
	note, err := s.checkCandidate(r.Context(), set, b, cluster.Actor(r.Context()))
	if err != nil {
		return cluster.Desired{}, err
	}
	return s.writeNoted(r.Context(), set, "", b, note)
}

// checkOnDefault applies settings of a role on the default config.
func checkOnDefault(role string, clusterWide, own config.DesiredSettings) error {
	cfg, err := config.ApplyDesired(config.Default(), role, clusterWide, own)
	if err == nil {
		_, err = transform.Compile(cfg.Processors)
	}
	if err != nil {
		return badRequest(err)
	}
	return nil
}

// checkCandidate runs the preflight of cluster-wide settings, or notes a
// publish anyway. The note has the actor and the affected instances.
func (s *Server) checkCandidate(
	ctx context.Context, set settingsSet, b desiredBody, actor string,
) (cluster.Note, error) {
	var note cluster.Note
	switch {
	case set.pf == nil:
	case b.Force:
		var err error
		if note, err = s.forcedNote(ctx, set, b); err != nil {
			return note, err
		}
	default:
		pf, err := s.preflight(ctx, set, b, actor)
		if err != nil {
			return note, err
		}
		note.Preflight = pf.ID
	}
	note.Actor = actor
	snap, err := s.snapshot(ctx)
	if err != nil {
		return note, err
	}
	for _, c := range cluster.Converge(snap, set.role, cluster.Desired{}, nil) {
		if c.State != cluster.ConvDisabled {
			note.Affected = append(note.Affected, c.Instance)
		}
	}
	return note, nil
}

func (s *Server) putInstanceSettings(of func() settingsSet) func(*http.Request) (cluster.Desired, error) {
	return func(r *http.Request) (cluster.Desired, error) {
		set := of()
		if set.d == nil {
			return cluster.Desired{}, errNoSettings
		}
		id := r.PathValue("instance")
		var b desiredBody
		if err := decode(r, &b); err != nil {
			return cluster.Desired{}, err
		}
		return s.publishInstance(r, set, id, b)
	}
}

// publishInstance checks and publishes a version of the overrides of one
// instance.
func (s *Server) publishInstance(r *http.Request, set settingsSet, id string, b desiredBody) (cluster.Desired, error) {
	if err := s.mayChange(r, b.Settings); err != nil {
		return cluster.Desired{}, err
	}
	_, scope := config.ScopesOf(set.role)
	if err := b.Settings.Check(scope); err != nil {
		return cluster.Desired{}, badRequest(err)
	}
	snap, err := s.snapshot(r.Context())
	if err != nil {
		return cluster.Desired{}, err
	}
	if set.role == registry.RoleAnalyzer {
		err = checkAnalyzer(snap, id, b.Settings)
	} else {
		err = checkOverrides(snap, id, b.Settings)
	}
	if err != nil {
		return cluster.Desired{}, err
	}
	if err := s.unmanaged(r.Context(), set, id, b.Settings); err != nil {
		return cluster.Desired{}, err
	}
	return s.writeNoted(r.Context(), set, id, b, cluster.Note{Actor: cluster.Actor(r.Context()), Affected: []string{id}})
}

// checkAnalyzer checks the overrides of an analyzer that has a status.
func checkAnalyzer(snap *cluster.Snapshot, id string, set config.DesiredSettings) error {
	list, _ := snap.Select(cluster.Filter{Instance: id, Current: true}, 0, 1)
	if len(list) == 0 || list[0].Role != registry.RoleAnalyzer {
		return httpError{http.StatusNotFound, "no status of analyzer " + id}
	}
	return checkOnDefault(registry.RoleAnalyzer, config.DesiredSettings{}, set)
}

// checkOverrides checks the overrides on the status of the ingestor: its
// receivers and destinations must exist, the tuning must be valid.
func checkOverrides(snap *cluster.Snapshot, id string, set config.DesiredSettings) error {
	list, _ := snap.Select(cluster.Filter{Instance: id, Current: true}, 0, 1)
	if len(list) == 0 || list[0].Details == nil || list[0].Details.Ingestor == nil {
		return httpError{http.StatusNotFound, "no status of ingestor " + id}
	}
	d := list[0].Details.Ingestor
	for _, kind := range slices.Sorted(maps.Keys(set.Receivers)) {
		if !slices.ContainsFunc(d.Receivers, func(x cluster.Receiver) bool { return x.Kind == kind }) {
			return badRequest(fmt.Errorf("ingestor %s has no receiver %q", id, kind))
		}
	}
	errs := []error{checkOnDefault(registry.RoleIngestor, config.DesiredSettings{},
		config.DesiredSettings{OwnSettings: set.OwnSettings})}
	for _, name := range slices.Sorted(maps.Keys(set.Destinations)) {
		if !slices.ContainsFunc(d.Destinations, func(x cluster.Destination) bool { return x.Name == name }) {
			errs = append(errs, fmt.Errorf("ingestor %s has no destination %q", id, name))
			continue
		}
		errs = append(errs, config.CheckTuning(name, set.Destinations[name]))
	}
	for _, name := range slices.Sorted(maps.Keys(set.Blackholes)) {
		if _, twice := set.Destinations[name]; twice {
			errs = append(errs, fmt.Errorf("%q is in destinations and in blackholes", name))
		}
		errs = append(errs, config.CheckTuning(name, set.Blackholes[name]))
	}
	if err := errors.Join(errs...); err != nil {
		return badRequest(err)
	}
	return nil
}

func (*Server) writeNoted(ctx context.Context, set settingsSet, id string, b desiredBody, note cluster.Note,
) (cluster.Desired, error) {
	out, err := set.d.WriteNoted(ctx, id, b.Version, b.Settings, note, time.Now())
	if errors.Is(err, cluster.ErrStale) {
		return cluster.Desired{}, httpError{http.StatusConflict, err.Error()}
	}
	return out, err
}

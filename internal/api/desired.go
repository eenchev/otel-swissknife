package api

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/registry"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/transform"
)

// desiredState is the deployment config of an ingestor (its config
// file) and the desired settings of Main that it applied on top.
type desiredState struct {
	mu      sync.Mutex
	base    *config.Config
	cluster config.DesiredSettings
	own     config.DesiredSettings
}

// withDesired is cfg (a reloaded config file) with the applied desired
// settings, or cfg alone when they do not fit it any more. The caller
// holds s.desired.mu.
func (s *Server) withDesired(cfg *config.Config) *config.Config {
	s.desired.base = cfg
	d := &s.desired
	if d.cluster.Empty() && d.own.Empty() {
		return cfg
	}
	out, err := config.ApplyDesired(cfg, s.role(), d.cluster, d.own)
	if err != nil {
		slog.Warn("the desired settings do not fit the reloaded config; the config file applies", "err", err)
		d.cluster, d.own = config.DesiredSettings{}, config.DesiredSettings{}
		return cfg
	}
	return out
}

// ApplyDesired applies the desired settings of Main on top of the
// deployment config, all or nothing: on an error the previous settings
// stay active (docs/cluster.md#settings-from-main).
func (s *Server) ApplyDesired(clusterWide, own config.DesiredSettings) error {
	d := &s.desired
	d.mu.Lock()
	defer d.mu.Unlock()
	base := d.base
	if base == nil {
		base = s.Config
	}
	cfg, err := config.ApplyDesired(base, s.role(), clusterWide, own)
	if err != nil {
		return err
	}
	if _, err := transform.Compile(cfg.Processors); err != nil {
		return err
	}
	prev := s.liveConfig()
	if err := s.applyRuntime(cfg); err != nil {
		if rerr := s.applyRuntime(prev); rerr != nil {
			slog.Error("desired settings: restoring the previous settings", "err", rerr)
		}
		return err
	}
	d.cluster, d.own = clusterWide, own
	s.P.Stats.Event(stats.EventReload, "desired settings of Main applied")
	return nil
}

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
		"of each ingestor: applied, pending, rejected or offline (Main only)", s.desiredSettings(ing)))
	h("PUT /api/v1/cluster/settings", withBody[desiredBody](do("Publish a new version of the cluster-wide "+
		"settings: response mode, processors, sampling, self-metric groups (Main only)", s.putSettings(ing))))
	h("GET /api/v1/cluster/settings/changes", do("List the changes of the desired settings of the ingestors "+
		"and analyzers, newest first: who, when, version, fields and instances; no values (Main only)",
		s.settingsChanges).withQuery("limit"))
	h("GET /api/v1/cluster/settings/{instance}", do("Get the overrides of one ingestor (Main only)",
		s.instanceSettings(ing)))
	h("PUT /api/v1/cluster/settings/{instance}", withBody[desiredBody](do("Publish a new version of the "+
		"overrides of one ingestor: receivers on or off, destination tuning, faults (Main only)",
		s.putInstanceSettings(ing))))
	h("GET /api/v1/cluster/analyzer-settings", do("Get the cluster-wide detector settings of the analyzers and "+
		"the state of each analyzer: applied, pending, rejected or offline (Main only)", s.desiredSettings(an)))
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

func (s *Server) desiredView(r *http.Request, set settingsSet) (desiredView, error) {
	if set.d == nil {
		return desiredView{}, errNoSettings
	}
	snap, err := s.snapshot(r)
	if err != nil {
		return desiredView{}, err
	}
	c, _, err := set.d.Read(r.Context(), "")
	if err != nil {
		return desiredView{}, err
	}
	ids, err := set.d.Overrides(r.Context())
	if err != nil {
		return desiredView{}, err
	}
	out := desiredView{Role: set.role, Cluster: c, Overrides: map[string]uint64{}}
	for _, id := range ids {
		d, _, err := set.d.Read(r.Context(), id)
		if err != nil {
			return desiredView{}, err
		}
		out.Overrides[id] = d.Version
	}
	out.Instances = cluster.Converge(snap, set.role, c.Version, out.Overrides)
	a := cluster.Actor(r.Context())
	out.TrafficEditor = slices.Contains(s.sharedStorage().TrafficEditors, a)
	out.Editor = out.TrafficEditor || slices.Contains(s.sharedStorage().SettingsEditors, a)
	return out, nil
}

func (s *Server) sharedStorage() config.SharedStorage {
	if s.Config == nil || s.Config.SharedStorage == nil {
		return config.SharedStorage{}
	}
	return *s.Config.SharedStorage
}

func (s *Server) instanceSettings(of func() settingsSet) func(*http.Request) (cluster.Desired, error) {
	return func(r *http.Request) (cluster.Desired, error) {
		set := of()
		if set.d == nil {
			return cluster.Desired{}, errNoSettings
		}
		d, _, err := set.d.Read(r.Context(), r.PathValue("instance"))
		if err != nil {
			return cluster.Desired{}, badRequest(err)
		}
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
	a, ss := cluster.Actor(r.Context()), s.sharedStorage()
	if set.Disruptive() {
		if !slices.Contains(ss.TrafficEditors, a) {
			return httpError{http.StatusForbidden, a + " is not in shared_storage.traffic_editors: only they can " +
				"switch receivers or destinations and inject faults"}
		}
		return nil
	}
	if !slices.Contains(ss.SettingsEditors, a) && !slices.Contains(ss.TrafficEditors, a) {
		return httpError{http.StatusForbidden, a + " is not in shared_storage.settings_editors"}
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
	note, err := s.checkCandidate(r, set, b)
	if err != nil {
		return cluster.Desired{}, err
	}
	snap, err := s.snapshot(r)
	if err != nil {
		return cluster.Desired{}, err
	}
	for _, c := range cluster.Converge(snap, set.role, 0, nil) {
		note.Affected = append(note.Affected, c.Instance)
	}
	return s.writeNoted(r, set, "", b, note)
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
// publish anyway.
func (s *Server) checkCandidate(r *http.Request, set settingsSet, b desiredBody) (cluster.Note, error) {
	if set.pf == nil {
		return cluster.Note{}, nil
	}
	if b.Force {
		return s.forcedNote(r, set, b.Preflight)
	}
	pf, err := s.preflight(r, set, b)
	return cluster.Note{Preflight: pf.ID}, err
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
		if err := s.mayChange(r, b.Settings); err != nil {
			return cluster.Desired{}, err
		}
		_, scope := config.ScopesOf(set.role)
		if err := b.Settings.Check(scope); err != nil {
			return cluster.Desired{}, badRequest(err)
		}
		snap, err := s.snapshot(r)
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
		return s.writeNoted(r, set, id, b, cluster.Note{Affected: []string{id}})
	}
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
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(set.Destinations)) {
		if !slices.ContainsFunc(d.Destinations, func(x cluster.Destination) bool { return x.Name == name }) {
			errs = append(errs, fmt.Errorf("ingestor %s has no destination %q", id, name))
			continue
		}
		errs = append(errs, config.CheckTuning(name, set.Destinations[name]))
	}
	if err := errors.Join(errs...); err != nil {
		return badRequest(err)
	}
	return nil
}

func (s *Server) writeNoted(r *http.Request, set settingsSet, id string, b desiredBody, note cluster.Note,
) (cluster.Desired, error) {
	note.Actor = cluster.Actor(r.Context())
	out, err := set.d.WriteNoted(r.Context(), id, b.Version, b.Settings, note, time.Now())
	if errors.Is(err, cluster.ErrStale) {
		return cluster.Desired{}, httpError{http.StatusConflict, err.Error()}
	}
	return out, err
}

// CheckDesired validates settings on the deployment config as
// ApplyDesired does, without applying them: for the preflight of Main.
// It returns a fingerprint of the deployment config.
func (s *Server) CheckDesired(clusterWide, own config.DesiredSettings) (string, error) {
	d := &s.desired
	d.mu.Lock()
	base := d.base
	d.mu.Unlock()
	if base == nil {
		base = s.Config
	}
	fp := fingerprint(base)
	cfg, err := config.ApplyDesired(base, s.role(), clusterWide, own)
	if err != nil {
		return fp, err
	}
	_, err = transform.Compile(cfg.Processors)
	return fp, err
}

// fingerprint identifies a config without its secrets.
func fingerprint(cfg *config.Config) string {
	b, err := yaml.Marshal(cfg.Redacted())
	if err != nil {
		return ""
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

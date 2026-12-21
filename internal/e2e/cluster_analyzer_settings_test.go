package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

// desiredAnalyzer is an analyzer API server that checks the preflights,
// applies the detector settings of Main and publishes what it applied.
type desiredAnalyzer struct {
	srv *api.Server
	n   *node
	app *cluster.Applier
	pub *registry.Publisher
	ls  *cluster.LiveStore
}

func newDesiredAnalyzer(t *testing.T, sh *shared, ds *cluster.DesiredStore, pf *cluster.PreflightStore,
	ls *cluster.LiveStore,
) *desiredAnalyzer {
	t.Helper()
	cfg := config.DefaultFor(config.RoleAnalyzer)
	cfg.SharedStorage = &config.SharedStorage{Type: "file", Dir: t.TempDir()}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	d := &desiredAnalyzer{ls: ls}
	d.n = startWith(t, "primary", func(s *api.Server) { s.Config, d.srv = cfg, s })
	d.app = &cluster.Applier{Store: ds, Instance: "an-1", Apply: d.srv.ApplyDesired}
	v := &cluster.Validator{
		Store: pf, Desired: ds, Instance: "an-1", Boot: "b1", AppVersion: "1.0", Check: d.srv.CheckDesired,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { v.Run(ctx, 20*time.Millisecond); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	pub, err := registry.NewPublisher(sh.st, d.status(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pub.Close(context.Background()) })
	d.pub = pub
	return d
}

func (d *desiredAnalyzer) status() registry.Status {
	st := d.app.State()
	b, err := json.Marshal(cluster.Details{Analyzer: &cluster.AnalyzerDetails{Desired: &st}})
	if err != nil {
		panic(err)
	}
	return registry.Status{
		Tenant: "default", Instance: "an-1", Role: "analyzer", Boot: "b1", Started: time.Now().Add(-time.Hour),
		Live: true, Ready: true, State: registry.StateReady, Details: b,
	}
}

// step applies the settings and publishes the status and the findings.
func (d *desiredAnalyzer) step(t *testing.T) {
	t.Helper()
	if err := d.app.Step(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	d.pub.Update(d.status())
	l := cluster.AnalyzerLive(d.n.p, time.Now())
	l.Instance, l.Boot = "an-1", "b1"
	if err := d.ls.Publish(t.Context(), l); err != nil {
		t.Fatal(err)
	}
}

// The detector pages of Main publish the settings of the analyzers: the
// analyzer checks the candidate, applies it, and Main shows the applied
// version and the limits that the checks use.
func TestMainPublishesAnalyzerSettings(t *testing.T) {
	sh := newShared(t)
	ds, err := cluster.NewDesiredStore(sh.st, "default", registry.RoleAnalyzer)
	if err != nil {
		t.Fatal(err)
	}
	pf, err := cluster.NewPreflightStore(sh.st, "default", registry.RoleAnalyzer)
	if err != nil {
		t.Fatal(err)
	}
	ls, err := cluster.NewLiveStore(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	an := newDesiredAnalyzer(t, sh, ds, pf, ls)
	an.step(t)
	ts := mainAPI(t, sh, func(s *api.Server) {
		s.AnalyzerDesired, s.AnalyzerPreflight = ds, pf
		s.Live = cluster.NewLiveView(ls, time.Millisecond, time.Minute)
		s.Config.SharedStorage = &config.SharedStorage{
			SettingsEditors: []string{"anonymous"}, PreflightTimeout: config.Duration(5 * time.Second),
		}
	})
	url := ts.URL + "/api/v1/cluster/analyzer-settings"
	eventually(t, "the analyzer in the registry", func() bool {
		var a settingsAnswer
		return getStatus(t, url, &a) == http.StatusOK && len(a.Instances) == 1
	})

	// The analyzer scope takes only the detector settings.
	ing := map[string]any{"version": 0, "settings": map[string]any{"response_mode": "async"}}
	if code, out := putJSON(t, url, ing); code != http.StatusBadRequest {
		t.Fatalf("an ingestor field: %d %s", code, out)
	}
	if code, out := putJSON(t, ts.URL+"/api/v1/duplicates/settings", map[string]any{"window": "-1s"}); code !=
		http.StatusBadRequest {
		t.Fatalf("a bad window: %d %s", code, out)
	}

	if code, out := putJSON(t, ts.URL+"/api/v1/limits", map[string]any{"max_attributes": 5}); code != http.StatusOK {
		t.Fatalf("limits on Main: %d %s", code, out)
	}
	if code, out := putJSON(t, ts.URL+"/api/v1/clockskew/settings",
		map[string]any{"future_tolerance": "2s", "max_delay": "1h"}); code != http.StatusOK {
		t.Fatalf("clock skew on Main: %d %s", code, out)
	}
	cur, _, err := ds.Read(t.Context(), "")
	if err != nil || cur.Version != 2 || cur.Settings.Limits == nil || cur.Settings.ClockSkew == nil {
		t.Fatalf("analyzer settings %+v %v", cur, err)
	}
	ch, err := ds.Changes(t.Context(), 10, time.Now())
	if err != nil || len(ch) != 2 || ch[0].Scope != config.ScopeAnalyzerCluster || ch[0].Preflight == "" ||
		!strings.Contains(strings.Join(ch[1].Fields, ","), "limits") {
		t.Fatalf("audit %+v %v", ch, err)
	}

	an.step(t)
	if got := an.n.p.Limits().MaxAttributes; got != 5 {
		t.Errorf("the analyzer limits: %d", got)
	}
	if got := an.n.p.Clock.Settings().FutureTolerance.D(); got != 2*time.Second {
		t.Errorf("the analyzer clock skew: %v", got)
	}
	eventually(t, "an-1 applied", func() bool {
		var a settingsAnswer
		return getStatus(t, url, &a) == http.StatusOK && len(a.Instances) == 1 &&
			a.Instances[0].State == cluster.ConvApplied
	})
	var l config.Limits
	eventually(t, "the limits of the analyzers on Main", func() bool {
		return getStatus(t, ts.URL+"/api/v1/limits", &l) == http.StatusOK && l.MaxAttributes == 5
	})
	// The pipeline simulator of Main starts from the draft of an
	// ingestor, with the limits of the analyzers.
	draft, err := json.Marshal(map[string]string{"draft": "processors: []\nlimits:\n  max_attributes: 99\n"})
	if err != nil {
		t.Fatal(err)
	}
	ingLive := &cluster.Live{
		Instance: "ing-1", Boot: "b1", Updated: time.Now(),
		Pipeline: map[string]json.RawMessage{"pipesim_draft": draft},
	}
	if err := ls.Publish(t.Context(), ingLive); err != nil {
		t.Fatal(err)
	}
	var d struct {
		Draft string `json:"draft"`
	}
	eventually(t, "the draft with the limits of the analyzers", func() bool {
		return getStatus(t, ts.URL+"/api/v1/pipeline/simulate/draft", &d) == http.StatusOK &&
			strings.Contains(d.Draft, "max_attributes: 5")
	})
}

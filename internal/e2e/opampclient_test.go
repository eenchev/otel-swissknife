package e2e

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/opampclient"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

func remoteOf(t *testing.T, text string) config.DesiredSettings {
	t.Helper()
	d, err := config.ParseRemote([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

const allRemote = `
response_mode: async
service_attributes: [app.name]
processors: [{name: a, type: transform, signal: traces, statements: ['set(attributes["a"], "b")']}]
sampling: {}
limits: {max_attributes: 5}
duplicates: {window: 1m}
clock_skew: {future_tolerance: 2s}
telemetry: {logs: {level: info}, metrics: {groups: {api: true}}}
`

// The API refuses each change of a section that the OpAMP server manages,
// and takes the changes of the other sections.
func TestManagedSections(t *testing.T) {
	var srv *api.Server
	n := startWith(t, "primary", func(s *api.Server) {
		srv = s
		s.OpAMPClient = func() opampclient.Status {
			return opampclient.Status{Connected: true, Config: opampclient.StatusApplied}
		}
	})
	base := n.api.URL + "/api/v1"
	if err := srv.ApplyRemote(remoteOf(t, allRemote)); err != nil {
		t.Fatal(err)
	}
	changes := []struct{ method, path, section string }{
		{http.MethodPut, "/processors", "processors"},
		{http.MethodPost, "/pii/redact", "processors"},
		{http.MethodPut, "/sampling", "sampling"},
		{http.MethodPut, "/limits", "limits"},
		{http.MethodPut, "/duplicates/settings", "duplicates"},
		{http.MethodPut, "/clockskew/settings", "clock_skew"},
		{http.MethodPut, "/self-metrics", "telemetry"},
		{http.MethodPut, "/self-telemetry", "telemetry"},
	}
	for _, c := range changes {
		code, out := sendJSON(t, c.method, base+c.path, map[string]any{})
		if code != http.StatusForbidden || !strings.Contains(string(out), c.section+" is managed by OpAMP") {
			t.Errorf("%s: %d %s", c.path, code, out)
		}
	}
	if code, out := putJSON(t, base+"/settings", map[string]any{"response_mode": "primary"}); code != http.StatusForbidden {
		t.Errorf("response mode: %d %s", code, out)
	}
	if code, _ := putJSON(t, base+"/settings", map[string]any{"service_attributes": []string{"x"}}); code != http.StatusForbidden {
		t.Errorf("service attributes: %d", code)
	}
	var st struct {
		Enabled   bool     `json:"enabled"`
		Connected bool     `json:"connected"`
		Managed   []string `json:"managed"`
		Sections  []string `json:"sections"`
	}
	getJSON(t, base+"/opamp/client", &st)
	if !st.Enabled || !st.Connected || !slices.Equal(st.Managed, config.RemoteSections()) || !slices.Equal(st.Sections, st.Managed) {
		t.Errorf("state %+v", st)
	}

	// Only the service attributes: the UI sends the two fields together.
	if err := srv.ApplyRemote(remoteOf(t, "service_attributes: [app.name]\n")); err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"response_mode": "async", "service_attributes": []string{"app.name"}}
	if code, out := putJSON(t, base+"/settings", body); code != http.StatusOK {
		t.Errorf("the same attributes: %d %s", code, out)
	}
	if code, out := putJSON(t, base+"/limits", map[string]any{"max_attributes": 7}); code != http.StatusOK {
		t.Errorf("limits: %d %s", code, out)
	}
	if err := srv.ApplyRemote(config.DesiredSettings{}); err != nil {
		t.Fatal(err)
	}
	if got := n.p.Limits().MaxAttributes; got != 7 {
		t.Errorf("limits of the user: %d", got)
	}
	y, err := srv.EffectiveConfig(t.Context())
	if err != nil || !strings.Contains(string(y), "max_attributes: 7") {
		t.Errorf("effective config: %v\n%s", err, y)
	}
}

// remoteMain is a Main with an ingestor and an analyzer that check the
// settings.
type remoteMain struct {
	srv      *api.Server
	url      string
	ing, an  *cluster.DesiredStore
	ingestor *fakeIngestor
	// bad is the key part whose writes fail.
	bad atomic.Value
}

// flakyStore refuses the writes to the keys with the part bad.
type flakyStore struct {
	objstore.Store
	bad *atomic.Value
}

func (f *flakyStore) Create(ctx context.Context, key string, b []byte) (objstore.Object, error) {
	if bad, _ := f.bad.Load().(string); bad != "" && strings.Contains(key, bad) {
		return objstore.Object{}, errors.New("the storage is full")
	}
	return f.Store.Create(ctx, key, b)
}

func newRemoteMain(t *testing.T, timeout time.Duration) *remoteMain {
	t.Helper()
	sh := newShared(t)
	m := &remoteMain{}
	stores := func(role string) (*cluster.DesiredStore, *cluster.PreflightStore) {
		ds, err := cluster.NewDesiredStore(&flakyStore{Store: sh.st, bad: &m.bad}, "default", role)
		if err != nil {
			t.Fatal(err)
		}
		pf, err := cluster.NewPreflightStore(sh.st, "default", role)
		if err != nil {
			t.Fatal(err)
		}
		return ds, pf
	}
	ingDS, ingPF := stores(registry.RoleIngestor)
	anDS, anPF := stores(registry.RoleAnalyzer)
	m.ing, m.an = ingDS, anDS
	m.ingestor = newFakeIngestor(t, sh, ingDS, ingPF, "ing-a", "async")
	m.url = mainAPI(t, sh, func(s *api.Server) {
		s.Receivers = receiver.New(s.P)
		m.srv, s.Desired, s.Preflight, s.AnalyzerDesired, s.AnalyzerPreflight = s, ingDS, ingPF, anDS, anPF
		s.Config.SharedStorage = &config.SharedStorage{Type: "file", Dir: "/shared"}
		s.Config.Cluster.Settings = config.ClusterSettings{Editors: []string{"anonymous"}, PreflightTimeout: config.Duration(timeout)}
	}).URL + "/api/v1"
	waitMembers(t, m.url+"/cluster/settings", 1)
	return m
}

func (m *remoteMain) published(t *testing.T) (ing, an cluster.Desired) {
	t.Helper()
	ing, _, err1 := m.ing.Read(t.Context(), "")
	an, _, err2 := m.an.Read(t.Context(), "")
	if err := errors.Join(err1, err2); err != nil {
		t.Fatal(err)
	}
	return ing, an
}

// Main publishes a config of the OpAMP server for the ingestors and the
// analyzers, or for none, and locks its sections.
func TestPublishRemote(t *testing.T) {
	m := newRemoteMain(t, 5*time.Second)
	m.ingestor.run(t)

	// The ingestor refuses it: nothing is published and nothing is locked.
	err := m.srv.PublishRemote(t.Context(), remoteOf(t, "response_mode: async\nlimits: {max_attributes: 5}\ntelemetry: {metrics: {groups: {api: true}}}\n"))
	if err == nil || !strings.Contains(err.Error(), "ing-a: rejected: this version has no answer mode") ||
		errors.Is(err, opampclient.ErrRetry) {
		t.Fatalf("rejected: %v", err)
	}
	if ing, an := m.published(t); ing.Version != 0 || an.Version != 0 || len(m.srv.Managed()) != 0 ||
		m.srv.LiveConfig().Telemetry.Metrics.Enabled("api") {
		t.Fatalf("after a rejection: %+v %+v %v", ing, an, m.srv.Managed())
	}

	good := remoteOf(t, "response_mode: primary\nlimits: {max_attributes: 5}\ntelemetry: {metrics: {groups: {api: true}}}\n")
	if err := m.srv.PublishRemote(t.Context(), good); err != nil {
		t.Fatal(err)
	}
	ing, an := m.published(t)
	if *ing.Settings.ResponseMode != "primary" || an.Settings.Limits.MaxAttributes != 5 || an.Settings.ResponseMode != nil ||
		ing.Settings.SelfMetrics == nil || an.Settings.SelfMetrics == nil || ing.Actor != "opamp" {
		t.Errorf("published %+v and %+v", ing, an)
	}
	if !m.srv.LiveConfig().Telemetry.Metrics.Enabled("api") {
		t.Error("the own metrics of Main do not follow")
	}
	if ok, err := m.srv.PublishedInSync(t.Context(), good); !ok || err != nil {
		t.Errorf("in sync: %t %v", ok, err)
	}
	if ok, _ := m.srv.PublishedInSync(t.Context(), remoteOf(t, "response_mode: async\n")); ok {
		t.Error("in sync with another config")
	}
	y, err := m.srv.EffectiveConfig(t.Context())
	if err != nil || !strings.Contains(string(y), "max_attributes: 5") {
		t.Errorf("effective config: %v\n%s", err, y)
	}

	// The same config again publishes nothing.
	if err := m.srv.PublishRemote(t.Context(), good); err != nil {
		t.Fatal(err)
	}
	if again, _ := m.published(t); again.Version != ing.Version {
		t.Errorf("version %d, want %d", again.Version, ing.Version)
	}
	m.locks(t, ing.Version, an.Version)

	// A config without limits gives them back to the config files.
	if err := m.srv.PublishRemote(t.Context(), remoteOf(t, "response_mode: primary\n")); err != nil {
		t.Fatal(err)
	}
	if _, an := m.published(t); an.Settings.Limits != nil || an.Settings.SelfMetrics != nil {
		t.Errorf("the limits stay: %+v", an.Settings)
	}
}

// locks checks that a user cannot publish a managed section, with the
// pages, for all instances or for one, and can publish the others.
func (m *remoteMain) locks(t *testing.T, ing, an uint64) {
	t.Helper()
	version := func(v uint64, set map[string]any) map[string]any {
		return map[string]any{"version": v, "settings": set}
	}
	keep := map[string]any{"groups": map[string]any{"api": true}}
	for _, c := range []struct {
		path string
		body map[string]any
		want int
	}{
		{"/limits", map[string]any{"max_attributes": 9}, http.StatusForbidden},
		{"/settings", map[string]any{"response_mode": "async"}, http.StatusForbidden},
		{"/cluster/settings", version(ing, map[string]any{"self_metrics": keep}), http.StatusForbidden},
		{"/cluster/analyzer-settings", version(an, map[string]any{}), http.StatusForbidden},
		{"/cluster/settings/ing-a", version(0, map[string]any{"self_metrics": map[string]any{"groups": map[string]any{"api": false}}}), http.StatusForbidden},
		{"/duplicates/settings", map[string]any{"window": "1m"}, http.StatusOK},
	} {
		if code, out := putJSON(t, m.url+c.path, c.body); code != c.want {
			t.Errorf("%s: %d %s, want %d", c.path, code, out, c.want)
		}
	}
}

// An ingestor that does not answer can answer later: the client tries
// again.
func TestPublishRemoteTimeout(t *testing.T) {
	m := newRemoteMain(t, 200*time.Millisecond)
	err := m.srv.PublishRemote(t.Context(), remoteOf(t, "response_mode: primary\n"))
	if !errors.Is(err, opampclient.ErrRetry) || !strings.Contains(err.Error(), "ing-a") {
		t.Errorf("no answer: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := m.srv.PublishRemote(ctx, remoteOf(t, "limits: {max_attributes: 5}\n")); err == nil {
		t.Error("a stopped publish is no error")
	}
	if len(m.srv.Managed()) != 0 {
		t.Errorf("managed %v", m.srv.Managed())
	}
}

// The publish for the analyzers fails after the one for the ingestors: the
// ingestors get their earlier settings back.
func TestPublishRemoteUndo(t *testing.T) {
	m := newRemoteMain(t, 5*time.Second)
	m.ingestor.run(t)
	if code, out := putJSON(t, m.url+"/cluster/settings",
		map[string]any{"version": 0, "settings": map[string]any{"sampling": map[string]any{}}}); code != http.StatusOK {
		t.Fatalf("publish: %d %s", code, out)
	}
	m.bad.Store("analyzer")
	set := remoteOf(t, "response_mode: primary\nlimits: {max_attributes: 5}\n")
	if err := m.srv.PublishRemote(t.Context(), set); !errors.Is(err, opampclient.ErrRetry) || !strings.Contains(err.Error(), "full") {
		t.Fatalf("a full storage: %v", err)
	}
	ing, an := m.published(t)
	if ing.Version != 3 || ing.Settings.ResponseMode != nil || ing.Settings.Sampling == nil || an.Version != 0 {
		t.Errorf("after the undo: %+v, analyzers %+v", ing, an)
	}
	if len(m.srv.Managed()) != 0 {
		t.Errorf("managed %v", m.srv.Managed())
	}
	m.bad.Store("")
	if err := m.srv.PublishRemote(t.Context(), set); err != nil {
		t.Errorf("the next try: %v", err)
	}
}
